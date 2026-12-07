(function () {
  "use strict";

  var SIZES = ["small", "medium", "large", "xlarge"];
  var SHORT = { small: "S", medium: "M", large: "L", xlarge: "XL" };
  var PALETTE = ["claude", "codex", "agy", "werk", "pi-rpc"];
  var RESERVED_TIERS = ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];
  var SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

  function clone(v) {
    return v === undefined ? undefined : JSON.parse(JSON.stringify(v));
  }

  function canon(v) {
    if (Array.isArray(v)) return v.map(canon);
    if (v && typeof v === "object") {
      var out = {};
      Object.keys(v).sort().forEach(function (k) { out[k] = canon(v[k]); });
      return out;
    }
    return v;
  }

  function same(a, b) {
    return JSON.stringify(canon(a)) === JSON.stringify(canon(b));
  }

  var SEED_CHOICES = {
    harnesses: [
      {
        harness: "claude",
        available: true,
        efforts: ["low", "medium", "high", "max"],
        models: [
          { id: "claude-haiku-4-5", efforts: ["low", "medium", "high"], thinking: false },
          { id: "claude-sonnet-4-6", efforts: ["low", "medium", "high"], thinking: true },
          { id: "claude-opus-4-6", efforts: ["low", "medium", "high", "max"], thinking: true }
        ]
      },
      {
        harness: "codex",
        available: true,
        efforts: ["low", "medium", "high", "xhigh"],
        models: [
          { id: "gpt-5.4", efforts: ["low", "medium", "high", "xhigh"], thinking: true },
          { id: "gpt-5.4-mini", efforts: ["low", "medium", "high"], thinking: false },
          { id: "gpt-5.3-codex", efforts: ["low", "medium", "high", "xhigh"], thinking: true }
        ]
      },
      {
        harness: "agy",
        available: true,
        efforts: ["low", "medium", "high"],
        models: [
          { id: "gemini-4-hydrogen", efforts: ["low", "medium", "high"], thinking: true },
          { id: "gemini-4-helium", efforts: ["low", "medium", "high"], thinking: true },
          { id: "gemini-3.5-pro", efforts: ["low", "medium", "high"], thinking: false }
        ]
      },
      {
        harness: "werk",
        available: true,
        model_providers: ["local/pangyo", "openrouter", "openai"],
        efforts: ["low", "medium", "high", "xhigh"],
        models: [
          { id: "local/pangyo/qwen4-35b-a3b-fp8", provider: "local/pangyo", efforts: ["low", "medium", "high"], thinking: true },
          { id: "local/pangyo/qwen3-235b-a22b-fp8", provider: "local/pangyo", efforts: ["low", "medium", "high"], thinking: true },
          { id: "local/pangyo/gpt-oss-120b", provider: "local/pangyo", efforts: ["low", "medium", "high"], thinking: false },
          { id: "openrouter/anthropic/claude-sonnet-4.5", provider: "openrouter", efforts: ["low", "medium", "high"], thinking: true },
          { id: "openrouter/anthropic/claude-opus-4.5", provider: "openrouter", efforts: ["low", "medium", "high", "xhigh"], thinking: true },
          { id: "openrouter/deepseek/deepseek-r1-0528", provider: "openrouter", efforts: ["medium", "high"], thinking: true },
          { id: "openai/gpt-5.4", provider: "openai", efforts: ["low", "medium", "high", "xhigh"], thinking: true },
          { id: "openai/o4-mini", provider: "openai", efforts: ["low", "medium", "high"], thinking: true }
        ]
      },
      {
        harness: "pi-rpc",
        available: true,
        efforts: ["low", "medium", "high"],
        models: [
          { id: "local-pi-fast", efforts: ["low", "medium"], thinking: false },
          { id: "local-pi-reasoning", efforts: ["low", "medium", "high"], thinking: true },
          { id: "pi-rpc-default", efforts: ["low", "medium", "high"], thinking: false }
        ]
      }
    ]
  };

  var SEED_ROUTING = {
    nodes: {
      explore: { "*": "@caller.*", small: "local-qwen-4-a3b" },
      implement: { "*": "claude-tiered:*" },
      review: { "*": "claude-tiered:large" },
      plan: { "*": "agy.medium" }
    },
    bundles: {
      "local-qwen-4-a3b": {
        harness: "werk",
        provider: "local/pangyo",
        model: "local/pangyo/qwen4-35b-a3b-fp8",
        effort: "high"
      },
      "claude-tiered": {
        slots: {
          small: { harness: "claude", model: "claude-haiku-4-5", effort: "low" },
          medium: { harness: "claude", model: "claude-sonnet-4-6", effort: "medium" },
          large: { harness: "claude", model: "claude-opus-4-6", effort: "high" }
        }
      },
      "hybrid-local-cloud": {
        slots: {
          small: { harness: "werk", provider: "local/pangyo", model: "local/pangyo/qwen4-35b-a3b-fp8", effort: "low" },
          medium: { harness: "werk", provider: "openrouter", model: "openrouter/anthropic/claude-sonnet-4.5", effort: "medium" },
          large: { harness: "codex", model: "gpt-5.4", effort: "high" },
          xlarge: { harness: "agy", model: "gemini-4-hydrogen", effort: "high" }
        }
      },
      "fast-pi-helper": {
        harness: "pi-rpc",
        model: "local-pi-fast",
        effort: "low"
      }
    }
  };

  var NODE_META = [
    { name: "explore", kind: "role", size: null },
    { name: "implement", kind: "group", size: null },
    { name: "review", kind: "role", size: "large" },
    { name: "plan", kind: "role", size: "medium" }
  ];

  var db = {
    revision: "rev-261207-01",
    seq: 1,
    routing: clone(SEED_ROUTING),
    choices: clone(SEED_CHOICES)
  };

  function parseBundleRef(ptr, bundleNames) {
    if (!ptr || ptr.charAt(0) === "@") return null;
    var colon = ptr.indexOf(":");
    if (colon >= 0) {
      var bName = ptr.slice(0, colon);
      if (bundleNames[bName]) return { name: bName, size: ptr.slice(colon + 1) || "*" };
      return null;
    }
    if (bundleNames[ptr]) return { name: ptr, size: "*" };
    return null;
  }

  function computeInboundRefs(routing) {
    var bundles = (routing && routing.bundles) || {};
    var nodes = (routing && routing.nodes) || {};
    var bundleNames = {};
    Object.keys(bundles).forEach(function (k) { bundleNames[k] = true; });
    var refsMap = {};
    Object.keys(bundles).forEach(function (k) { refsMap[k] = []; });

    Object.keys(nodes).forEach(function (nodeName) {
      var ptrs = nodes[nodeName] || {};
      Object.keys(ptrs).forEach(function (sel) {
        var parsed = parseBundleRef(ptrs[sel], bundleNames);
        if (parsed && refsMap[parsed.name]) {
          refsMap[parsed.name].push({
            node: nodeName,
            selector: sel,
            label: nodeName + " · " + (sel === "*" ? "*" : (SHORT[sel] || sel))
          });
        }
      });
    });
    return refsMap;
  }

  function buildView(routing, choices) {
    var r = routing || { nodes: {}, bundles: {} };
    var refsMap = computeInboundRefs(r);
    var bundlesObj = r.bundles || {};
    var bundlesList = Object.keys(bundlesObj).map(function (name) {
      var raw = clone(bundlesObj[name]);
      var refs = refsMap[name] || [];
      return Object.assign({
        name: name,
        refs: refs.length,
        inbound: refs.map(function (x) { return x.label; })
      }, raw);
    });

    var nodesList = NODE_META.map(function (meta) {
      var ptrs = clone((r.nodes && r.nodes[meta.name]) || {});
      return {
        name: meta.name,
        kind: meta.kind,
        size: meta.size,
        pointers: ptrs
      };
    });

    return {
      nodes: nodesList,
      bundles: bundlesList,
      harnesses: (choices.harnesses || []).map(function (h) { return h.harness; })
    };
  }

  function harnessEntry(harnessName) {
    var key = String(harnessName || "").trim().toLowerCase();
    return (db.choices.harnesses || []).find(function (h) {
      return String(h.harness || "").toLowerCase() === key;
    }) || null;
  }

  function providerOptions(harnessName) {
    if (String(harnessName || "").toLowerCase() !== "werk") return [];
    var h = harnessEntry("werk");
    return h && Array.isArray(h.model_providers) ? h.model_providers.slice() : ["local/pangyo", "openrouter", "openai"];
  }

  function modelOptions(harnessName, providerFilter) {
    var h = harnessEntry(harnessName);
    if (!h || !Array.isArray(h.models)) return [];
    return h.models.filter(function (m) {
      if (!providerFilter) return true;
      return (m.provider || "") === providerFilter;
    }).map(function (m) {
      return {
        id: m.id,
        provider: m.provider || "",
        efforts: Array.isArray(m.efforts) ? m.efforts.slice() : (h.efforts || []).slice(),
        thinking: m.thinking === true
      };
    });
  }

  function effortOptions(harnessName, modelId, currentEffort) {
    var h = harnessEntry(harnessName);
    var entry = h && Array.isArray(h.models) ? h.models.find(function (m) { return m.id === modelId; }) : null;
    var efforts = (entry && Array.isArray(entry.efforts) && entry.efforts.length)
      ? entry.efforts
      : (h && Array.isArray(h.efforts) ? h.efforts : []);
    var out = [""].concat(efforts);
    if (currentEffort && out.indexOf(currentEffort) < 0) out.push(currentEffort);
    return out;
  }

  function validateBundleName(name, existingBundles, originalName) {
    var trimmed = String(name || "").trim();
    if (!trimmed) return "번들 이름을 입력하세요.";
    if (!SLUG.test(trimmed)) return "소문자 영문, 숫자, 하이픈(-)만 사용할 수 있습니다. (예: local-qwen-4-a3b)";
    if (RESERVED_TIERS.indexOf(trimmed) >= 0) return "'" + trimmed + "'은(는) 예약된 티어 이름입니다.";
    if (NODE_META.some(function (n) { return n.name === trimmed; })) return "'" + trimmed + "'은(는) 이미 라우팅 노드 이름으로 사용 중입니다.";
    if (trimmed !== originalName && existingBundles && Object.prototype.hasOwnProperty.call(existingBundles, trimmed)) {
      return "'" + trimmed + "' 이름의 번들이 이미 존재합니다.";
    }
    return "";
  }

  function validateSlot(slot) {
    if (!slot) return "";
    var h = harnessEntry(slot.harness);
    if (!h) return "알 수 없는 하네스입니다: " + (slot.harness || "(없음)");
    if (h.available === false) return slot.harness + " 하네스를 현재 사용할 수 없습니다.";
    if (!String(slot.model || "").trim()) return "모델을 선택하세요.";
    return "";
  }

  function resolveSlot(slot, size) {
    if (!slot) {
      return {
        size: size,
        short: SHORT[size],
        isCallerSink: true,
        harness: "caller",
        available: true,
        label: "caller." + SHORT[size]
      };
    }
    var err = validateSlot(slot);
    var h = harnessEntry(slot.harness);
    return {
      size: size,
      short: SHORT[size],
      isCallerSink: false,
      harness: slot.harness,
      provider: slot.provider || "",
      model: String(slot.model || "").trim(),
      effort: slot.effort || "",
      available: Boolean(h && h.available !== false),
      error: err
    };
  }

  function resolveBundlePreview(bundleDraft) {
    if (!bundleDraft) return [];
    var isMulti = Boolean(bundleDraft.slots);
    return SIZES.map(function (size) {
      var slot = isMulti ? (bundleDraft.slots[size] || null) : bundleDraft;
      return resolveSlot(slot, size);
    });
  }

  function toPersistedBundle(draft) {
    if (!draft) return null;
    if (draft.slots) {
      var slots = {};
      SIZES.forEach(function (size) {
        var s = draft.slots[size];
        if (!s) return;
        var item = { harness: s.harness, model: String(s.model || "").trim() };
        if (s.harness === "werk" && s.provider) item.provider = s.provider;
        if (s.effort) item.effort = s.effort;
        slots[size] = item;
      });
      return { slots: slots };
    }
    var single = { harness: draft.harness, model: String(draft.model || "").trim() };
    if (draft.harness === "werk" && draft.provider) single.provider = draft.provider;
    if (draft.effort) single.effort = draft.effort;
    return single;
  }

  function rewriteBundleRenameInNodes(nodes, fromName, toName) {
    if (!nodes || !fromName || !toName || fromName === toName) return;
    Object.keys(nodes).forEach(function (nodeName) {
      var ptrs = nodes[nodeName] || {};
      Object.keys(ptrs).forEach(function (sel) {
        var val = ptrs[sel];
        if (val === fromName) {
          ptrs[sel] = toName;
        } else if (typeof val === "string" && val.indexOf(fromName + ":") === 0) {
          ptrs[sel] = toName + val.slice(fromName.length);
        }
      });
    });
  }

  function getSupportChoices() {
    return clone(db.choices);
  }

  function getTierRouting() {
    return {
      revision: db.revision,
      routing: clone(db.routing),
      view: buildView(db.routing, db.choices)
    };
  }

  function saveTierRouting(req) {
    var nextRouting = clone((req && req.value) || db.routing);
    if (req && Array.isArray(req.bundle_renames)) {
      req.bundle_renames.forEach(function (rn) {
        rewriteBundleRenameInNodes(nextRouting.nodes, rn.from, rn.to);
      });
    } else if (req && req.bundle_rename && req.bundle_rename.from && req.bundle_rename.to) {
      rewriteBundleRenameInNodes(nextRouting.nodes, req.bundle_rename.from, req.bundle_rename.to);
    }
    db.seq += 1;
    db.revision = "rev-261207-" + String(db.seq).padStart(2, "0");
    db.routing = nextRouting;
    return {
      ok: true,
      revision: db.revision,
      routing: clone(db.routing),
      view: buildView(db.routing, db.choices)
    };
  }

  function resetFixtures() {
    db.seq = 1;
    db.revision = "rev-261207-01";
    db.routing = clone(SEED_ROUTING);
    db.choices = clone(SEED_CHOICES);
    return getTierRouting();
  }

  window.WsMockApi = {
    SIZES: SIZES,
    SHORT: SHORT,
    PALETTE: PALETTE,
    clone: clone,
    same: same,
    buildView: buildView,
    computeInboundRefs: computeInboundRefs,
    getSupportChoices: getSupportChoices,
    getTierRouting: getTierRouting,
    saveTierRouting: saveTierRouting,
    resetFixtures: resetFixtures,
    providerOptions: providerOptions,
    modelOptions: modelOptions,
    effortOptions: effortOptions,
    validateBundleName: validateBundleName,
    validateSlot: validateSlot,
    resolveBundlePreview: resolveBundlePreview,
    toPersistedBundle: toPersistedBundle,
    rewriteBundleRenameInNodes: rewriteBundleRenameInNodes
  };
})();
