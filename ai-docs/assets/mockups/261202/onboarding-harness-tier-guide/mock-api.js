// Mock API adapter for Werkschaft First-Run Harness Setup & Tier Configuration.
// Mirrors the production dashboard endpoints:
//   GET  /support/choices
//   GET  /api/account/status
//   POST /api/account/harness-auth/{start,cancel,complete}
//   GET  /api/config/snapshot?scope=global
//   POST /api/config/set
//   POST /api/config/reset
(function (root) {
  "use strict";

  var TIER_ORDER = ["small", "medium", "large", "xlarge"];
  var HARNESS_ORDER = ["claude", "codex", "agy"];

  // Authoritative built-in defaults from agents-plugin-tool/internal/wsconfig/config.go (lines 715-738).
  var BUILTIN_TIERS = {
    codex: {
      small: { backend: "codex", model: "gpt-5.6-luna", effort: "high" },
      medium: { backend: "codex", model: "gpt-6.1-terra", effort: "high" },
      large: { backend: "codex", model: "gpt-6.2-sol", effort: "high" },
      xlarge: { backend: "codex", model: "gpt-6.2-sol", effort: "xhigh" }
    },
    claude: {
      small: { backend: "claude", model: "haiku", effort: "high" },
      medium: { backend: "claude", model: "sonnet", effort: "medium" },
      large: { backend: "claude", model: "sonnet", effort: "high" },
      xlarge: { backend: "claude", model: "opus", effort: "high" }
    },
    agy: {
      small: { backend: "agy", model: "gemini-4-hydrogen", effort: "medium" },
      medium: { backend: "agy", model: "gemini-4-hydrogen", effort: "high" },
      large: { backend: "agy", model: "gemini-4-neon", effort: "high" },
      xlarge: { backend: "agy", model: "gemini-4-neon", effort: "xhigh" }
    }
  };

  var HARNESS_CATALOG = {
    claude: {
      harness: "claude",
      lead: true,
      models: [
        { id: "haiku", thinking: true },
        { id: "sonnet", thinking: true },
        { id: "opus", thinking: true, planGated: true }
      ],
      efforts: ["low", "medium", "high", "max"]
    },
    codex: {
      harness: "codex",
      lead: true,
      models: [
        { id: "gpt-5.6-luna", thinking: true },
        { id: "gpt-6.1-terra", thinking: true },
        { id: "gpt-6.2-sol", thinking: true, planGated: true }
      ],
      efforts: ["low", "medium", "high", "xhigh"]
    },
    agy: {
      harness: "agy",
      lead: true,
      models: [
        { id: "gemini-4-hydrogen", thinking: true },
        { id: "gemini-4-neon", thinking: true },
        { id: "gemini-4-carbon", thinking: true },
        { id: "gemini-3.8-flash", thinking: false }
      ],
      efforts: ["low", "medium", "high", "xhigh"]
    }
  };

  var SUGGESTED_FALLBACKS = {
    codex: {
      large: { backend: "codex", model: "gpt-6.1-terra", effort: "high" },
      xlarge: { backend: "codex", model: "gpt-6.1-terra", effort: "xhigh" }
    },
    claude: {
      xlarge: { backend: "claude", model: "sonnet", effort: "high" }
    }
  };

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  function createMockApi() {
    var state = {
      scenario: "default", // "default" | "plan_gated"
      overrides: {
        codex: {},
        claude: {},
        agy: {}
      },
      harnessAvailability: {
        claude: { available: true, authRequired: false, signIn: null, error: "" },
        codex: { available: true, authRequired: false, signIn: null, error: "" },
        agy: { available: true, authRequired: true, signIn: null, error: "" }
      },
      piRuntime: {
        installed: false,
        version: "",
        installing: false
      },
      signInSeq: 0,
      onboardingCompleted: false
    };

    function getRestrictedModels(harness) {
      if (state.scenario !== "plan_gated") return [];
      if (harness === "codex") return ["gpt-6.2-sol"];
      return [];
    }

    function isModelRestricted(harness, model) {
      return getRestrictedModels(harness).indexOf(String(model || "").trim()) >= 0;
    }

    function buildEntry(harness, tier) {
      var def = clone(BUILTIN_TIERS[harness][tier]);
      var ov = state.overrides[harness] && state.overrides[harness][tier] ? clone(state.overrides[harness][tier]) : null;
      var effective = ov ? clone(ov) : clone(def);
      var restricted = isModelRestricted(harness, effective.model);
      var warnings = [];
      if (restricted) {
        warnings.push({
          code: "plan_model_unavailable",
          model: effective.model,
          tier: tier,
          harness: harness
        });
      }
      var layers = [
        { scope: "builtin", value: def }
      ];
      if (ov) {
        layers.push({ scope: "global", selected: ov, value: ov });
      }
      return {
        key: "agents.tier",
        selectors: { harness: harness, tier: tier },
        value: effective,
        default: def,
        source_scope: ov ? "global" : "builtin",
        source_bucket: harness,
        editable: true,
        warnings: warnings,
        layers: layers
      };
    }

    function buildChoices() {
      var harnesses = HARNESS_ORDER.map(function (id) {
        var cat = HARNESS_CATALOG[id];
        var avail = state.harnessAvailability[id];
        var restricted = getRestrictedModels(id);
        return {
          harness: id,
          available: !!avail.available,
          lead: cat.lead,
          error: avail.error || "",
          models: cat.models.map(function (m) {
            return {
              id: m.id,
              thinking: !!m.thinking,
              plan_restricted: restricted.indexOf(m.id) >= 0
            };
          }),
          efforts: cat.efforts.slice()
        };
      });
      return {
        harnesses: harnesses,
        pickers: [],
        tiers: TIER_ORDER.slice()
      };
    }

    function buildAccountStatus() {
      var harnessAuth = HARNESS_ORDER.map(function (id) {
        var avail = state.harnessAvailability[id];
        return {
          harness: id,
          available: !!avail.available,
          auth_required: !!avail.authRequired,
          sign_in: avail.signIn ? clone(avail.signIn) : { state: "idle" }
        };
      });
      return {
        harness_auth: harnessAuth,
        pi_runtime: clone(state.piRuntime)
      };
    }

    function buildSnapshot() {
      var entries = [
        {
          key: "dashboard.onboarding_completed",
          selectors: {},
          value: state.onboardingCompleted,
          default: false,
          source_scope: state.onboardingCompleted ? "global" : "builtin",
          editable: true,
          layers: [{ scope: "builtin", value: false }]
        }
      ];
      HARNESS_ORDER.forEach(function (harness) {
        TIER_ORDER.forEach(function (tier) {
          entries.push(buildEntry(harness, tier));
        });
      });
      return {
        scope: "global",
        target: "",
        context: { worktree: "", session: "" },
        path: "~/.werkschaft/config.json",
        session_harness: "codex",
        entries: entries
      };
    }

    function delay(ms, payload) {
      return new Promise(function (resolve) {
        setTimeout(function () { resolve(clone(payload)); }, ms);
      });
    }

    function request(url, opts) {
      opts = opts || {};
      var method = String(opts.method || "GET").toUpperCase();
      var body = null;
      if (opts.body && typeof opts.body === "string") {
        try { body = JSON.parse(opts.body); } catch (_) { body = null; }
      } else if (opts.body && typeof opts.body === "object") {
        body = opts.body;
      }

      if (method === "GET" && url === "/support/choices") {
        return delay(45, { ok: true, status: 200, data: buildChoices() });
      }
      if (method === "GET" && url === "/api/account/status") {
        return delay(45, { ok: true, status: 200, data: buildAccountStatus() });
      }
      if (method === "GET" && url.indexOf("/api/config/snapshot") === 0) {
        return delay(45, { ok: true, status: 200, data: buildSnapshot() });
      }
      if (method === "POST" && url === "/api/config/set") {
        return handleConfigSet(body);
      }
      if (method === "POST" && url === "/api/config/reset") {
        return handleConfigReset(body);
      }
      if (method === "POST" && url === "/api/account/harness-auth/start") {
        return handleAuthStart(body);
      }
      if (method === "POST" && url === "/api/account/harness-auth/complete") {
        return handleAuthComplete(body);
      }
      if (method === "POST" && url === "/api/account/harness-auth/cancel") {
        return handleAuthCancel(body);
      }
      return delay(30, { ok: false, status: 404, data: { error: { code: "not_found", message: "Unknown mock endpoint" } } });
    }

    function handleConfigSet(body) {
      if (!body || body.key !== "agents.tier" || !body.selectors) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Invalid setting or selector." } } });
      }
      var harness = String(body.selectors.harness || "").trim();
      var tier = String(body.selectors.tier || "").trim();
      if (HARNESS_ORDER.indexOf(harness) < 0 || TIER_ORDER.indexOf(tier) < 0) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Unknown harness or tier." } } });
      }
      var val = body.value || {};
      var model = String(val.model || "").trim();
      var effort = String(val.effort || "").trim();
      var backend = String(val.backend || harness).trim() || harness;
      if (!model) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Model is required." } } });
      }
      var allowedEfforts = HARNESS_CATALOG[harness].efforts;
      if (effort && allowedEfforts.indexOf(effort) < 0) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Unsupported effort for harness." } } });
      }

      var def = BUILTIN_TIERS[harness][tier];
      var nextVal = { backend: backend, model: model, effort: effort || def.effort };
      if (nextVal.backend === def.backend && nextVal.model === def.model && nextVal.effort === def.effort) {
        delete state.overrides[harness][tier];
      } else {
        state.overrides[harness][tier] = nextVal;
      }

      var entry = buildEntry(harness, tier);
      return delay(80, {
        ok: true,
        status: 200,
        data: {
          entry: entry,
          affected_entries: [entry],
          warnings: entry.warnings
        }
      });
    }

    function handleConfigReset(body) {
      if (!body || body.key !== "agents.tier" || !body.selectors) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Invalid setting or selector." } } });
      }
      var harness = String(body.selectors.harness || "").trim();
      var tier = String(body.selectors.tier || "").trim();
      if (HARNESS_ORDER.indexOf(harness) < 0 || TIER_ORDER.indexOf(tier) < 0) {
        return delay(40, { ok: false, status: 400, data: { error: { code: "invalid_request", message: "Unknown harness or tier." } } });
      }
      delete state.overrides[harness][tier];
      var entry = buildEntry(harness, tier);
      return delay(70, {
        ok: true,
        status: 200,
        data: {
          entry: entry,
          affected_entries: [entry],
          warnings: entry.warnings
        }
      });
    }

    function handleAuthStart(body) {
      var harness = body && body.harness;
      if (!state.harnessAvailability[harness]) {
        return delay(40, { ok: false, status: 400, data: { error: "unknown_harness" } });
      }
      var attemptId = "auth-" + (++state.signInSeq);
      state.harnessAvailability[harness].signIn = {
        attempt: attemptId,
        state: "waiting",
        authorize_url: "https://accounts.example.invalid/oauth/authorize?harness=" + encodeURIComponent(harness),
        stdin_ready: true,
        callback_ready: true
      };
      return delay(65, {
        ok: true,
        status: 200,
        data: {
          attempt: attemptId,
          state: "waiting",
          authorize_url: state.harnessAvailability[harness].signIn.authorize_url
        }
      });
    }

    function handleAuthComplete(body) {
      var harness = body && body.harness;
      if (!state.harnessAvailability[harness]) {
        return delay(40, { ok: false, status: 400, data: { error: "unknown_harness" } });
      }
      state.harnessAvailability[harness].authRequired = false;
      state.harnessAvailability[harness].signIn = {
        attempt: (body && body.attempt) || "",
        state: "succeeded"
      };
      return delay(75, { ok: true, status: 200, data: { ok: true } });
    }

    function handleAuthCancel(body) {
      var harness = body && body.harness;
      if (state.harnessAvailability[harness]) {
        state.harnessAvailability[harness].signIn = null;
      }
      return delay(40, { ok: true, status: 200, data: { ok: true } });
    }

    function setScenario(name) {
      state.scenario = name === "plan_gated" ? "plan_gated" : "default";
      return state.scenario;
    }

    function getScenario() {
      return state.scenario;
    }

    function getSuggestedFallback(harness, tier) {
      return SUGGESTED_FALLBACKS[harness] && SUGGESTED_FALLBACKS[harness][tier]
        ? clone(SUGGESTED_FALLBACKS[harness][tier])
        : null;
    }

    function getBuiltinDefaults() {
      return clone(BUILTIN_TIERS);
    }

    return {
      request: request,
      setScenario: setScenario,
      getScenario: getScenario,
      getSuggestedFallback: getSuggestedFallback,
      getBuiltinDefaults: getBuiltinDefaults,
      TIER_ORDER: TIER_ORDER.slice(),
      HARNESS_ORDER: HARNESS_ORDER.slice()
    };
  }

  root.WsOnboardingMockApi = {
    create: createMockApi,
    BUILTIN_TIERS: clone(BUILTIN_TIERS),
    TIER_ORDER: TIER_ORDER.slice(),
    HARNESS_ORDER: HARNESS_ORDER.slice()
  };
})(window);
