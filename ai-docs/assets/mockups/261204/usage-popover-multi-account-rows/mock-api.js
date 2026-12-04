/* Cleanly separated mock API adapter modeling:
 *   GET  /rail/usage?history=1
 *   GET  /api/account/status
 *   POST /api/account/slots/switch
 * Zero network calls, zero localStorage (opaque-origin sandbox safe).
 */
(function (window) {
  "use strict";

  var DUR = {
    five_hour: 5 * 3600000,
    seven_day: 7 * 86400000
  };

  function makeCurveSamples(harness, group, kind, source, resetsAt, curPct, asOf, shape) {
    var dur = DUR[kind];
    var start = resetsAt - dur;
    var elapsed = Math.max(0.05, Math.min(0.95, (asOf - start) / dur));
    var steps = 8;
    var out = [];
    for (var i = 0; i <= steps; i++) {
      var t = i / steps;
      var frac = t * elapsed;
      var ts = Math.round(start + frac * dur);
      var eased = shape === "fast"
        ? Math.pow(t, 0.72)
        : shape === "late"
          ? Math.pow(t, 1.45)
          : (0.45 * t + 0.55 * Math.pow(t, 1.1));
      var pct = Math.max(0, Math.min(100, Number((curPct * eased).toFixed(1))));
      out.push({
        harness: harness,
        group: group || "",
        kind: kind,
        source: source,
        resetsAt: resetsAt,
        asOf: ts,
        percent: pct
      });
    }
    return out;
  }

  function makeSlotQuota(harness, group, slotId, now, cfg) {
    var r5 = now + cfg.rem5hMin * 60000;
    var r7 = now + cfg.rem7dHours * 3600000;
    var asOf = now - (cfg.ageMin || 2) * 60000;
    var src = harness + ":" + (group || "main") + ":" + slotId;
    var w5 = { kind: "five_hour", percent: cfg.p5, resetsAt: r5, asOf: asOf };
    var w7 = { kind: "seven_day", percent: cfg.p7, resetsAt: r7, asOf: asOf };
    return {
      harness: harness,
      group: group || "",
      slotId: slotId,
      asOf: asOf,
      source: src,
      windows: [w5, w7],
      samples: makeCurveSamples(harness, group, "five_hour", src, r5, cfg.p5, asOf, cfg.shape5)
        .concat(makeCurveSamples(harness, group, "seven_day", src, r7, cfg.p7, asOf, cfg.shape7))
    };
  }

  function buildScenarioState(scenarioId, now) {
    var slots = {};
    var quotas = {}; // key: `${harness}|${group}|${slotId}`
    var conversations = [];

    function addQuota(harness, group, slotId, cfg) {
      quotas[harness + "|" + (group || "") + "|" + slotId] = makeSlotQuota(harness, group, slotId, now, cfg);
    }

    if (scenarioId === "single") {
      slots = {
        claude: [
          { id: "default", harness: "claude", label: "기본", implicit: true, active: true, email: "personal@gmail.com" }
        ],
        codex: [
          { id: "default", harness: "codex", label: "기본", implicit: true, active: true, email: "personal@gmail.com" }
        ],
        agy: [
          { id: "default", harness: "agy", label: "기본", implicit: true, active: true, email: "personal@gmail.com" }
        ],
        "pi-rpc": [
          { id: "default", harness: "pi-rpc", label: "기본", implicit: true, active: true }
        ]
      };
      addQuota("claude", "", "default", { p5: 44, p7: 61, rem5hMin: 215, rem7dHours: 64, shape5: "fast", shape7: "mid" });
      addQuota("codex", "", "default", { p5: 31, p7: 52, rem5hMin: 162, rem7dHours: 88, shape5: "mid", shape7: "mid" });
      addQuota("agy", "gemini", "default", { p5: 26, p7: 48, rem5hMin: 196, rem7dHours: 76, shape5: "late", shape7: "mid" });
      addQuota("agy", "claude_gpt", "default", { p5: 64, p7: 73, rem5hMin: 174, rem7dHours: 70, shape5: "fast", shape7: "fast" });
      conversations = [];
    } else if (scenarioId === "expanded") {
      slots = {
        claude: [
          { id: "default", harness: "claude", label: "기본", implicit: true, active: true },
          { id: "work", harness: "claude", label: "work@company.com", active: false },
          { id: "alt", harness: "claude", label: "alt-dev@gmail.com", active: false, uncachedOnPartial: true }
        ],
        codex: [
          { id: "default", harness: "codex", label: "기본", implicit: true, active: true },
          { id: "team-a", harness: "codex", label: "team-a@company.com", active: false, uncachedOnPartial: true }
        ],
        agy: [
          { id: "default", harness: "agy", label: "기본", implicit: true, active: true },
          { id: "work", harness: "agy", label: "work@company.com", active: false, uncachedOnPartial: true }
        ],
        "pi-rpc": [
          { id: "default", harness: "pi-rpc", label: "기본", implicit: true, active: true },
          { id: "work-or", harness: "pi-rpc", label: "work-openrouter", active: false }
        ]
      };
      addQuota("claude", "", "default", { p5: 44, p7: 61, rem5hMin: 215, rem7dHours: 64, shape5: "fast", shape7: "mid" });
      addQuota("claude", "", "work", { p5: 18, p7: 35, rem5hMin: 242, rem7dHours: 92, shape5: "late", shape7: "late", ageMin: 6 });
      addQuota("claude", "", "alt", { p5: 72, p7: 84, rem5hMin: 112, rem7dHours: 41, shape5: "fast", shape7: "fast", ageMin: 14 });

      addQuota("codex", "", "default", { p5: 31, p7: 52, rem5hMin: 162, rem7dHours: 88, shape5: "mid", shape7: "mid" });
      addQuota("codex", "", "team-a", { p5: 57, p7: 41, rem5hMin: 138, rem7dHours: 106, shape5: "fast", shape7: "late", ageMin: 9 });

      addQuota("agy", "gemini", "default", { p5: 26, p7: 48, rem5hMin: 196, rem7dHours: 76, shape5: "late", shape7: "mid" });
      addQuota("agy", "claude_gpt", "default", { p5: 64, p7: 73, rem5hMin: 174, rem7dHours: 70, shape5: "fast", shape7: "fast" });
      addQuota("agy", "gemini", "work", { p5: 12, p7: 29, rem5hMin: 224, rem7dHours: 98, shape5: "late", shape7: "late", ageMin: 11 });
      addQuota("agy", "claude_gpt", "work", { p5: 39, p7: 44, rem5hMin: 198, rem7dHours: 90, shape5: "mid", shape7: "mid", ageMin: 11 });

      conversations = [
        { id: "conv-cl-1", backend: "claude", label: "wsflow popover 리팩터링", process: true, status: "running", lifecycle: "active_on", account_slot_id: "default" },
        { id: "conv-cx-1", backend: "codex", label: "mcp 테스트 검증 워커", process: true, status: "idle", lifecycle: "active_on", account_slot_id: "default" },
        { id: "conv-ag-1", backend: "agy", label: "멀티 계정 UX 목업 리뷰", process: true, status: "running", lifecycle: "active_on", account_slot_id: "default" },
        { id: "conv-pi-1", backend: "pi-rpc", label: "보조 요약 에이전트", process: true, status: "idle", lifecycle: "active_on", account_slot_id: "default" }
      ];
    } else {
      // "mixed" default: Cl 2 · Cx 1 · Ag 2x2 · Pi 2
      slots = {
        claude: [
          { id: "default", harness: "claude", label: "기본", implicit: true, active: true },
          { id: "work", harness: "claude", label: "work@company.com", active: false }
        ],
        codex: [
          { id: "default", harness: "codex", label: "기본", implicit: true, active: true }
        ],
        agy: [
          { id: "default", harness: "agy", label: "기본", implicit: true, active: true },
          { id: "work", harness: "agy", label: "work@company.com", active: false, uncachedOnPartial: true }
        ],
        "pi-rpc": [
          { id: "default", harness: "pi-rpc", label: "기본", implicit: true, active: true },
          { id: "work-or", harness: "pi-rpc", label: "work-openrouter", active: false }
        ]
      };
      addQuota("claude", "", "default", { p5: 44, p7: 61, rem5hMin: 215, rem7dHours: 64, shape5: "fast", shape7: "mid" });
      addQuota("claude", "", "work", { p5: 18, p7: 35, rem5hMin: 242, rem7dHours: 92, shape5: "late", shape7: "late", ageMin: 5 });

      addQuota("codex", "", "default", { p5: 31, p7: 52, rem5hMin: 162, rem7dHours: 88, shape5: "mid", shape7: "mid" });

      addQuota("agy", "gemini", "default", { p5: 26, p7: 48, rem5hMin: 196, rem7dHours: 76, shape5: "late", shape7: "mid" });
      addQuota("agy", "claude_gpt", "default", { p5: 64, p7: 73, rem5hMin: 174, rem7dHours: 70, shape5: "fast", shape7: "fast" });
      addQuota("agy", "gemini", "work", { p5: 12, p7: 29, rem5hMin: 224, rem7dHours: 98, shape5: "late", shape7: "late", ageMin: 11 });
      addQuota("agy", "claude_gpt", "work", { p5: 39, p7: 44, rem5hMin: 198, rem7dHours: 90, shape5: "mid", shape7: "mid", ageMin: 11 });

      conversations = [
        { id: "conv-cl-1", backend: "claude", label: "wsflow popover 리팩터링", process: true, status: "running", lifecycle: "active_on", account_slot_id: "default" },
        { id: "conv-ag-1", backend: "agy", label: "멀티 계정 UX 목업 리뷰", process: true, status: "running", lifecycle: "active_on", account_slot_id: "default" },
        { id: "conv-pi-1", backend: "pi-rpc", label: "보조 요약 에이전트", process: true, status: "idle", lifecycle: "active_on", account_slot_id: "default" }
      ];
    }

    return {
      scenarioId: scenarioId,
      slots: slots,
      quotas: quotas,
      conversations: conversations
    };
  }

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  function createMockApi() {
    var baseNow = Date.now();
    var cacheMode = "full"; // "full" | "partial"
    var currentScenario = "mixed";
    var state = buildScenarioState(currentScenario, baseNow);
    var probedAfterSwitch = Object.create(null);
    var apiLog = [];

    function isSlotCached(harness, slotObj) {
      if (!slotObj || slotObj.active) return true;
      if (cacheMode === "full") return true;
      if (probedAfterSwitch[harness + "|" + slotObj.id]) return true;
      return !slotObj.uncachedOnPartial;
    }

    function activeSlotId(harness) {
      var list = state.slots[harness] || [];
      for (var i = 0; i < list.length; i++) {
        if (list[i].active) return list[i].id;
      }
      return list[0] ? list[0].id : "default";
    }

    function buildUsageResponse() {
      var entries = [];
      var historySamples = [];
      var agyHistorySamples = [];
      var slotPreviews = {};

      // Claude
      var clActive = activeSlotId("claude");
      var clQ = state.quotas["claude||" + clActive];
      if (clQ) {
        entries.push({
          harness: "claude",
          group: "",
          asOf: clQ.asOf,
          source: clQ.source,
          windows: clone(clQ.windows)
        });
        historySamples = historySamples.concat(clone(clQ.samples));
      }

      // Codex
      var cxActive = activeSlotId("codex");
      var cxQ = state.quotas["codex||" + cxActive];
      if (cxQ) {
        entries.push({
          harness: "codex",
          group: "",
          asOf: cxQ.asOf,
          source: cxQ.source,
          windows: clone(cxQ.windows)
        });
        historySamples = historySamples.concat(clone(cxQ.samples));
      }

      // Antigravity (gemini + claude_gpt)
      var agActive = activeSlotId("agy");
      ["gemini", "claude_gpt"].forEach(function (grp) {
        var q = state.quotas["agy|" + grp + "|" + agActive];
        if (q) {
          entries.push({
            harness: "agy",
            group: grp,
            label: grp === "gemini" ? "Gemini Models" : "Claude / GPT",
            asOf: q.asOf,
            source: q.source,
            windows: clone(q.windows)
          });
          agyHistorySamples = agyHistorySamples.concat(clone(q.samples));
        }
      });

      // Slot previews / multi-account usage payloads (both active & inactive)
      ["claude", "codex", "agy"].forEach(function (harness) {
        slotPreviews[harness] = {};
        (state.slots[harness] || []).forEach(function (slot) {
          var cached = isSlotCached(harness, slot);
          if (!cached) {
            slotPreviews[harness][slot.id] = { cached: false };
            return;
          }
          if (harness === "agy") {
            var qG = state.quotas["agy|gemini|" + slot.id];
            var qC = state.quotas["agy|claude_gpt|" + slot.id];
            slotPreviews[harness][slot.id] = {
              cached: true,
              asOf: qG ? qG.asOf : baseNow,
              groups: {
                gemini: qG ? clone(qG) : null,
                claude_gpt: qC ? clone(qC) : null
              }
            };
          } else {
            var q = state.quotas[harness + "||" + slot.id];
            slotPreviews[harness][slot.id] = q
              ? Object.assign({ cached: true }, clone(q))
              : { cached: false };
          }
        });
      });

      return {
        entries: entries,
        warnPercent: 80,
        critPercent: 95,
        history: { schema_version: 1, status: "ok", samples: historySamples },
        agyHistory: { schema_version: 1, status: "ok", samples: agyHistorySamples },
        slotPreviews: slotPreviews
      };
    }

    function buildAccountStatusResponse() {
      var slotsCopy = {};
      Object.keys(state.slots).forEach(function (h) {
        slotsCopy[h] = state.slots[h].map(function (s) {
          return Object.assign({}, s, { cached: isSlotCached(h, s) });
        });
      });
      var agySlots = state.slots.agy || [];
      return {
        loopback_peer: true,
        slots: slotsCopy,
        harness_auth: [
          {
            harness: "agy",
            label: "Antigravity",
            single_slot: agySlots.length <= 1,
            available: true,
            probed: true,
            auth_required: false
          }
        ],
        pi_runtime: { installed: true },
        conversations: clone(state.conversations)
      };
    }

    return {
      getNow: function () { return baseNow; },
      getScenario: function () { return currentScenario; },
      getCacheMode: function () { return cacheMode; },
      setScenario: function (scenarioId) {
        currentScenario = scenarioId;
        baseNow = Date.now();
        probedAfterSwitch = Object.create(null);
        state = buildScenarioState(scenarioId, baseNow);
      },
      setCacheMode: function (mode) {
        cacheMode = mode === "partial" ? "partial" : "full";
      },
      fetchUsage: function (opts) {
        if (opts && opts.refresh) {
          baseNow = Date.now();
        }
        return Promise.resolve(buildUsageResponse());
      },
      fetchAccountStatus: function () {
        return Promise.resolve(buildAccountStatusResponse());
      },
      switchSlot: function (payload) {
        var req = payload || {};
        if (req.conversation_id) {
          var targetConv = null;
          for (var i = 0; i < state.conversations.length; i++) {
            if (state.conversations[i].id === req.conversation_id) {
              targetConv = state.conversations[i];
              break;
            }
          }
          if (!targetConv) {
            return Promise.reject(new Error("conversation_not_found"));
          }
          if (req.mode === "now") {
            targetConv.account_slot_id = req.slot_id;
            delete targetConv.pending_account_slot;
          } else {
            targetConv.pending_account_slot = req.slot_id;
          }
          var convRes = {
            ok: true,
            conversation_id: targetConv.id,
            slot_id: req.slot_id,
            mode: req.mode === "now" ? "restarted_2a" : "queued"
          };
          apiLog.unshift({
            method: "POST",
            path: "/api/account/slots/switch",
            body: clone(req),
            res: clone(convRes),
            at: Date.now()
          });
          return Promise.resolve(convRes);
        }

        var harness = req.harness;
        var slotId = req.slot_id;
        var list = state.slots[harness] || [];
        var matched = null;
        list.forEach(function (s) {
          s.active = s.id === slotId;
          if (s.active) matched = s;
        });
        if (!matched) {
          return Promise.reject(new Error("slot_not_found"));
        }
        // Switching to a slot probes its live quota if it wasn't cached yet.
        probedAfterSwitch[harness + "|" + slotId] = true;

        // Queue active running conversations on this harness that use a different slot.
        var queuedCount = 0;
        state.conversations.forEach(function (c) {
          if (c.backend === harness) {
            if (c.account_slot_id !== slotId) {
              c.pending_account_slot = slotId;
              queuedCount++;
            } else {
              delete c.pending_account_slot;
            }
          }
        });

        var res = {
          ok: true,
          mode: "harness_default",
          harness: harness,
          slot_id: slotId,
          label: matched.label,
          queued_count: queuedCount
        };
        apiLog.unshift({
          method: "POST",
          path: "/api/account/slots/switch",
          body: clone(req),
          res: clone(res),
          at: Date.now()
        });
        if (apiLog.length > 8) apiLog.length = 8;
        return Promise.resolve(res);
      },
      getLastApiCall: function () {
        return apiLog[0] || null;
      }
    };
  }

  window.MockUsageApi = createMockApi();
})(window);
