(function (root) {
  "use strict";

  // Simulated zero-disk-I/O RAM ring buffer backing:
  //   GET /api/ephemeral/calls
  //   GET /api/ephemeral/calls/<id>
  //   /rail/events (event: "ephemeral-calls")
  var CAPACITY = 12;
  var now = Date.now();

  var INITIAL_CALLS = [
    {
      id: "ep_01jf9a8w1r",
      seq: 19,
      status: "running",
      attribution: {
        caller_family: "supervisor-stage1",
        purpose: "워커 스톨 1차 분류 (Triage)",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "codex",
        model: "gpt-5.4-mini",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 4200,
        started_at: now - 3920,
        ended_at: null,
        queued_ms: 280,
        exec_ms: 3920
      },
      usage: null,
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "You are supervisor-stage1, a stateless one-shot worker triage classifier.\n" +
        "Inspect the recent exec tail and heartbeat delta, then return strict JSON:\n" +
        '{"decision":"healthy|stalled|looping|escalate_stage2","confidence":0.0,"reason":"..."}',
      prompt:
        "worker_id: agy-worker-07\n" +
        "ticket: 261201-feat-ephemeral-ring-buffer\n" +
        "idle_seconds: 94\n" +
        "last_tool: mcp_ws_exec_shell (go test ./internal/ephemeral/...)\n" +
        "tail:\n" +
        "ok  \tgithub.com/kang-sw/devenv/internal/ephemeral\t0.812s\n" +
        "waiting for stderr flush...",
      output: "",
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf9a8t4q",
      seq: 18,
      status: "queued",
      attribution: {
        caller_family: "compaction-summary",
        purpose: "세션 컨텍스트 컴팩션 요약",
        owning_session: "ws-worker-03",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "codex",
        model: "gpt-5.4-mini",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 950,
        started_at: null,
        ended_at: null,
        queued_ms: 950,
        exec_ms: null
      },
      usage: null,
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "Summarize the evicted conversation turn block concisely while preserving file paths, commit SHAs, and unresolved blockers.",
      prompt:
        "session: ws-worker-03\n" +
        "messages_to_compact: 18\n" +
        "token_estimate: 24800\n" +
        "transcript_excerpt:\n" +
        "- Verified internal/mcp/ephemeral_routes.go handler tests\n" +
        "- Pending: wire /rail/events ephemeral-calls fan-out",
      output: "",
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf9a7c2m",
      seq: 17,
      status: "failed",
      attribution: {
        caller_family: "tier-router",
        purpose: "동적 티어 라우팅 분류 (JSON Schema)",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "codex",
        model: "gpt-5.4-mini",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 38000,
        started_at: now - 37810,
        ended_at: now - 36540,
        queued_ms: 190,
        exec_ms: 1270
      },
      usage: {
        input_tokens: 1140,
        output_tokens: 96,
        cached_tokens: 512,
        total_tokens: 1236
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: true
      },
      system_prompt:
        "Classify the incoming task complexity into exactly one tier (`small`, `medium`, `large`, `xlarge`) matching schema:\n" +
        '{"type":"object","required":["tier","rationale"],"properties":{"tier":{"enum":["small","medium","large","xlarge"]},"rationale":{"type":"string"}}}',
      prompt:
        "task_title: Refactor EphemeralPool ring buffer eviction under concurrent SSE subscribers\n" +
        "files_touched: 4\n" +
        "tests_required: unit + race detector",
      output: "",
      raw_rejected_output:
        "```json\n" +
        "{\n" +
        '  "tier": "high",\n' +
        '  "rationale": "Concurrent ring buffer synchronization requires careful lock ordering.",\n' +
        '  "confidence": 0.91\n' +
        "}\n" +
        "```\n" +
        "Note: chose 'high' instead of medium/large.",
      error: {
        code: "SCHEMA_VALIDATION_FAILED",
        message: 'JSON schema mismatch at $.tier: "high" is not in enum ["small","medium","large","xlarge"]; trailing markdown prose prevented direct JSON decode.',
        async_cleanup: null
      },
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf9a5x9k",
      seq: 16,
      status: "succeeded",
      attribution: {
        caller_family: "companion-director",
        purpose: "컴패니언 턴 연출 디렉팅",
        owning_session: "companion-ui",
        context_mode: "BoundedRotation",
        rotation_turn: 4,
        rotation_limit: 8
      },
      runtime: {
        harness: "claude",
        model: "sonnet-4.5",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 82000,
        started_at: now - 81840,
        ended_at: now - 79620,
        queued_ms: 160,
        exec_ms: 2220
      },
      usage: {
        input_tokens: 3420,
        output_tokens: 215,
        cached_tokens: 2100,
        total_tokens: 3635
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "You are companion-director running in BoundedRotation mode (max 8 turns before fresh worker rotation).\n" +
        "Emit subtle mood, gaze, and micro-caption cues synchronized to dashboard phase transitions.",
      prompt:
        "rotation_turn: 4/8 (context retained from turns 1..3)\n" +
        "event: tool_burst_completed\n" +
        "active_phase: replying\n" +
        "recent_caption: \"테스트 스위트 검증 중\"",
      output:
        '{\n' +
        '  "mood": "focused_calm",\n' +
        '  "pose": "nod_once",\n' +
        '  "caption": "구현 검증 완료, 다음 단계 대기",\n' +
        '  "ttl_ms": 4500\n' +
        '}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf9a3p7b",
      seq: 15,
      status: "timed_out",
      attribution: {
        caller_family: "supervisor-stage2",
        purpose: "워커 교착 심층 에스컬레이션",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "claude",
        model: "haiku-4.5",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 210000,
        started_at: now - 209690,
        ended_at: now - 149690,
        queued_ms: 310,
        exec_ms: 60000
      },
      usage: null,
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "You are supervisor-stage2. Diagnose deadlock or stalled subprocess root cause and recommend interrupt, steer, or wait.",
      prompt:
        "worker_id: codex-worker-02\n" +
        "stage1_verdict: escalate_stage2\n" +
        "stalled_duration_s: 245\n" +
        "open_handles: 3",
      output: "",
      raw_rejected_output: "",
      error: {
        code: "EXEC_TIMEOUT",
        message: "Execution exceeded 60s hard cap (60,000ms). Caller context cancelled immediately; subprocess group teardown running asynchronously.",
        async_cleanup: "비동기 정리 진행됨 (pgid teardown scheduled, slot returned to pool)"
      },
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf99z21a",
      seq: 14,
      status: "succeeded",
      attribution: {
        caller_family: "compaction-summary",
        purpose: "대형 빌드 로그 압축 요약",
        owning_session: "ws-worker-01",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "codex",
        model: "gpt-5.4-mini",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 310000,
        started_at: now - 309820,
        ended_at: now - 306110,
        queued_ms: 180,
        exec_ms: 3710
      },
      usage: {
        input_tokens: 9840,
        output_tokens: 412,
        cached_tokens: 0,
        total_tokens: 10252
      },
      flags: {
        redacted: true,
        truncated: true,
        has_raw_rejected: false
      },
      system_prompt:
        "Compress large command/transcript input into an actionable summary. Never echo secrets.",
      prompt:
        "env_check:\n" +
        "WS_API_TOKEN=***\n" +
        "build_log_head:\n" +
        "go test -race ./internal/wsdashboard/...\n" +
        "=== RUN   TestEphemeralRingBufferWrap\n" +
        "--- PASS: TestEphemeralRingBufferWrap (0.04s)\n" +
        "build_log_tail:\n" +
        "PASS\n" +
        "ok  \tgithub.com/kang-sw/devenv/internal/wsdashboard\t1.942s",
      output:
        "## Compaction Summary\n" +
        "- `internal/wsdashboard` full `-race` test suite passed (1.942s).\n" +
        "- Masked token `WS_API_TOKEN` was excluded from output.\n" +
        "- Next: wire bottom-bar trigger layout and run css collision checks.",
      raw_rejected_output: "",
      error: null,
      redactions: [
        { field: "prompt", offset: 24, rule: "api_key", length: 38, count: 1 }
      ],
      stored_trunc: {
        prompt: {
          original_bytes: 22480,
          head_bytes: 112,
          tail_bytes: 98
        }
      }
    },
    {
      id: "ep_01jf99w88d",
      seq: 13,
      status: "cancelled",
      attribution: {
        caller_family: "supervisor-stage1",
        purpose: "워커 스톨 1차 분류 (Triage)",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "codex",
        model: "gpt-5.4-mini",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 480000,
        started_at: now - 479810,
        ended_at: now - 479190,
        queued_ms: 190,
        exec_ms: 620
      },
      usage: null,
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "You are supervisor-stage1, a stateless one-shot worker triage classifier.",
      prompt:
        "worker_id: agy-worker-04\n" +
        "idle_seconds: 62",
      output: "",
      raw_rejected_output: "",
      error: {
        code: "CALLER_CANCELLED",
        message: "Worker emitted heartbeat before classification finished; caller cancelled in-flight request.",
        async_cleanup: null
      },
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf99s03c",
      seq: 12,
      status: "succeeded",
      attribution: {
        caller_family: "tier-router",
        purpose: "동적 티어 라우팅 분류 (JSON Schema)",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "claude",
        model: "haiku-4.5",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 640000,
        started_at: now - 639890,
        ended_at: now - 639120,
        queued_ms: 110,
        exec_ms: 770
      },
      usage: {
        input_tokens: 890,
        output_tokens: 48,
        cached_tokens: 512,
        total_tokens: 938
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "Classify the incoming task complexity into exactly one tier (`small`, `medium`, `large`, `xlarge`) matching schema.",
      prompt:
        "task_title: Add bottom-bar status badge CSS tokens\nfiles_touched: 2",
      output:
        '{\n' +
        '  "tier": "small",\n' +
        '  "rationale": "Scoped stylesheet update following existing pill pattern."\n' +
        '}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    }
  ];

  // Live state
  var state = {
    capacity: CAPACITY,
    nextSeq: 20,
    evictedCount: 11,
    calls: INITIAL_CALLS.map(cloneObj),
    listeners: []
  };

  function cloneObj(o) {
    return JSON.parse(JSON.stringify(o));
  }

  function summarizeCall(c) {
    return {
      id: c.id,
      seq: c.seq,
      status: c.status,
      attribution: cloneObj(c.attribution),
      runtime: cloneObj(c.runtime),
      lifecycle: cloneObj(c.lifecycle),
      usage: c.usage ? cloneObj(c.usage) : null,
      flags: cloneObj(c.flags),
      error_code: c.error ? c.error.code : null
    };
  }

  function buildSnapshot() {
    var active = 0;
    var queued = 0;
    for (var i = 0; i < state.calls.length; i++) {
      var st = state.calls[i].status;
      if (st === "running" || st === "starting") active++;
      else if (st === "queued") queued++;
    }
    return {
      capacity: state.capacity,
      active: active,
      queued: queued,
      total_recorded: state.nextSeq - 1,
      evicted_count: state.evictedCount,
      calls: state.calls.map(summarizeCall)
    };
  }

  function emitEvent(kind, callId) {
    var snap = buildSnapshot();
    var payload = {
      event: "ephemeral-calls",
      kind: kind,
      call_id: callId || null,
      snapshot: snap
    };
    for (var i = 0; i < state.listeners.length; i++) {
      try {
        state.listeners[i](payload);
      } catch (err) {
        // Ignore subscriber errors in mock emitter
      }
    }
  }

  function pushToRing(record) {
    state.calls.unshift(record);
    if (state.calls.length > state.capacity) {
      state.calls.pop();
      state.evictedCount++;
    }
  }

  function findCall(id) {
    for (var i = 0; i < state.calls.length; i++) {
      if (state.calls[i].id === id) return state.calls[i];
    }
    return null;
  }

  function randomId() {
    return "ep_" + Math.random().toString(36).slice(2, 11);
  }

  function buildTemplate(kind, seq) {
    var ts = Date.now();
    if (kind === "supervisor") {
      return {
        id: randomId(),
        seq: seq,
        status: "queued",
        attribution: {
          caller_family: "supervisor-stage1",
          purpose: "워커 스톨 1차 분류 (Triage)",
          owning_session: "ws-lead / #04",
          context_mode: "PureOneShot",
          rotation_turn: null,
          rotation_limit: null
        },
        runtime: { harness: "codex", model: "gpt-5.4-mini", effort: "low" },
        lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
        usage: null,
        flags: { redacted: false, truncated: false, has_raw_rejected: false },
        system_prompt:
          "You are supervisor-stage1, a stateless one-shot worker triage classifier.\nReturn JSON: {\"decision\":\"healthy|stalled|escalate_stage2\",\"reason\":\"...\"}",
        prompt:
          "worker_id: agy-worker-11\n" +
          "idle_seconds: 78\n" +
          "last_tool: mcp_ws_tickets_verify",
        output: "",
        raw_rejected_output: "",
        error: null,
        redactions: [],
        stored_trunc: null,
        _simTarget: {
          outcome: "succeeded",
          execDuration: 1900,
          output: '{\n  "decision": "healthy",\n  "confidence": 0.94,\n  "reason": "Waiting on verification command completion; output progressing."\n}',
          usage: { input_tokens: 720, output_tokens: 58, cached_tokens: 256, total_tokens: 778 }
        }
      };
    }

    if (kind === "compaction") {
      return {
        id: randomId(),
        seq: seq,
        status: "queued",
        attribution: {
          caller_family: "compaction-summary",
          purpose: "세션 컨텍스트 컴팩션 요약",
          owning_session: "ws-worker-05",
          context_mode: "PureOneShot",
          rotation_turn: null,
          rotation_limit: null
        },
        runtime: { harness: "codex", model: "gpt-5.4-mini", effort: "medium" },
        lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
        usage: null,
        flags: { redacted: true, truncated: true, has_raw_rejected: false },
        system_prompt: "Summarize evicted conversation context without losing paths or test verdicts.",
        prompt:
          "session: ws-worker-05\n" +
          "AUTH_KEY=***\n" +
          "diff_stat_head:\n" +
          " internal/mcp/ephemeral_pool.go | 118 +++++++++++++++++++++++\n" +
          "diff_stat_tail:\n" +
          " 4 files changed, 290 insertions(+), 12 deletions(-)",
        output: "",
        raw_rejected_output: "",
        error: null,
        redactions: [{ field: "prompt", offset: 29, rule: "secret_key", length: 32, count: 1 }],
        stored_trunc: { prompt: { original_bytes: 18940, head_bytes: 108, tail_bytes: 94 } },
        _simTarget: {
          outcome: "succeeded",
          execDuration: 2400,
          output: "## Compacted Context\n- Implemented `EphemeralPool.Execute` ring buffer hook (capacity 32).\n- Masked secret key excluded cleanly.",
          usage: { input_tokens: 6420, output_tokens: 290, cached_tokens: 0, total_tokens: 6710 }
        }
      };
    }

    if (kind === "schema_error") {
      return {
        id: randomId(),
        seq: seq,
        status: "queued",
        attribution: {
          caller_family: "tier-router",
          purpose: "동적 티어 라우팅 분류 (JSON Schema)",
          owning_session: "ws-lead / #04",
          context_mode: "PureOneShot",
          rotation_turn: null,
          rotation_limit: null
        },
        runtime: { harness: "claude", model: "haiku-4.5", effort: "low" },
        lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
        usage: null,
        flags: { redacted: false, truncated: false, has_raw_rejected: true },
        system_prompt:
          "Return strict JSON matching {\"tier\":\"small|medium|large|xlarge\",\"rationale\":\"string\"}.",
        prompt:
          "task_title: Live simulation schema validation test\nscope: ephemeral audit panel",
        output: "",
        raw_rejected_output: "",
        error: null,
        redactions: [],
        stored_trunc: null,
        _simTarget: {
          outcome: "failed",
          execDuration: 1500,
          raw_rejected_output: '{"tier": "XL", "reason": "Multi-file SSE + popover alignment"}',
          error: {
            code: "SCHEMA_VALIDATION_FAILED",
            message: 'JSON schema mismatch: $.tier="XL" invalid (expected small|medium|large|xlarge); missing required property "rationale".',
            async_cleanup: null
          },
          usage: { input_tokens: 680, output_tokens: 34, cached_tokens: 0, total_tokens: 714 }
        }
      };
    }

    // timeout
    return {
      id: randomId(),
      seq: seq,
      status: "queued",
      attribution: {
        caller_family: "supervisor-stage2",
        purpose: "워커 교착 심층 에스컬레이션",
        owning_session: "ws-lead / #04",
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: { harness: "claude", model: "haiku-4.5", effort: "medium" },
      lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
      usage: null,
      flags: { redacted: false, truncated: false, has_raw_rejected: false },
      system_prompt:
        "You are supervisor-stage2. Inspect deep subprocess hang and decide escalation.",
      prompt:
        "worker_id: codex-worker-09\nstalled_duration_s: 310\ntrace_depth: full",
      output: "",
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null,
      _simTarget: {
        outcome: "timed_out",
        execDuration: 2800,
        reportedExecMs: 60000,
        error: {
          code: "EXEC_TIMEOUT",
          message: "Execution hit 60s hard deadline (simulated). Caller unblocked; async process cleanup dispatched.",
          async_cleanup: "비동기 정리 진행됨 (process group SIGTERM -> SIGKILL queued)"
        },
        usage: null
      }
    };
  }

  // Advance ticking timers for initially-running or queued records
  setInterval(function () {
    var changed = false;
    var t = Date.now();
    for (var i = 0; i < state.calls.length; i++) {
      var c = state.calls[i];
      if (c.status === "running" && c.lifecycle.started_at) {
        c.lifecycle.exec_ms = t - c.lifecycle.started_at;
        changed = true;
      } else if (c.status === "queued" && c.lifecycle.created_at) {
        c.lifecycle.queued_ms = t - c.lifecycle.created_at;
        changed = true;
      }
    }
    if (changed) emitEvent("tick", null);
  }, 500);

  // Also gently finish the seed running/queued entries only if user doesn't mind?
  // Better: keep seed ep_01jf9a8w1r running for ~12s or until user simulates/cancels,
  // or let seed items stay steady unless simulated? Keeping seed running item ticking
  // gives immediate live feel on page open! Let's let it stay running unless cancelled.

  var api = {
    // Mirrors GET /api/ephemeral/calls
    listCalls: function () {
      return Promise.resolve(buildSnapshot());
    },

    // Mirrors GET /api/ephemeral/calls/<id>
    getCall: function (id) {
      var rec = findCall(id);
      if (!rec) {
        return Promise.reject({ status: 404, message: "Ring buffer entry evicted or not found" });
      }
      var copy = cloneObj(rec);
      delete copy._simTarget;
      return Promise.resolve(copy);
    },

    // Mirrors /rail/events "ephemeral-calls" subscription
    subscribe: function (fn) {
      if (typeof fn !== "function") return function () {};
      state.listeners.push(fn);
      return function () {
        state.listeners = state.listeners.filter(function (x) { return x !== fn; });
      };
    },

    // Live simulation trigger for preview toolbar
    simulate: function (kind) {
      var seq = state.nextSeq++;
      var rec = buildTemplate(kind, seq);
      var target = rec._simTarget;
      pushToRing(rec);
      emitEvent("created", rec.id);

      // queued -> starting
      setTimeout(function () {
        var cur = findCall(rec.id);
        if (!cur || cur.status === "cancelled") return;
        cur.status = "starting";
        cur.lifecycle.queued_ms = Date.now() - cur.lifecycle.created_at;
        emitEvent("updated", cur.id);

        // starting -> running
        setTimeout(function () {
          var runCur = findCall(rec.id);
          if (!runCur || runCur.status === "cancelled") return;
          runCur.status = "running";
          runCur.lifecycle.started_at = Date.now();
          runCur.lifecycle.queued_ms = runCur.lifecycle.started_at - runCur.lifecycle.created_at;
          runCur.lifecycle.exec_ms = 0;
          emitEvent("updated", runCur.id);

          // running -> terminal
          setTimeout(function () {
            var endCur = findCall(rec.id);
            if (!endCur || endCur.status === "cancelled") return;
            endCur.status = target.outcome;
            endCur.lifecycle.ended_at = Date.now();
            endCur.lifecycle.exec_ms = target.reportedExecMs || (endCur.lifecycle.ended_at - endCur.lifecycle.started_at);
            if (target.output) endCur.output = target.output;
            if (target.raw_rejected_output) endCur.raw_rejected_output = target.raw_rejected_output;
            if (target.error) endCur.error = cloneObj(target.error);
            if (target.usage) endCur.usage = cloneObj(target.usage);
            emitEvent("completed", endCur.id);
          }, target.execDuration);
        }, 280);
      }, 360);

      return rec.id;
    },

    cancelCall: function (id) {
      var cur = findCall(id);
      if (!cur) return Promise.resolve(false);
      if (cur.status !== "queued" && cur.status !== "starting" && cur.status !== "running") {
        return Promise.resolve(false);
      }
      var ts = Date.now();
      cur.status = "cancelled";
      cur.lifecycle.ended_at = ts;
      if (cur.lifecycle.started_at) {
        cur.lifecycle.exec_ms = ts - cur.lifecycle.started_at;
      } else {
        cur.lifecycle.queued_ms = ts - cur.lifecycle.created_at;
      }
      cur.error = {
        code: "USER_CANCELLED",
        message: "Cancelled from EphemeralPool audit popover.",
        async_cleanup: "비동기 정리 진행됨"
      };
      emitEvent("completed", cur.id);
      return Promise.resolve(true);
    }
  };

  root.MockEphemeralAPI = api;
})(window);
