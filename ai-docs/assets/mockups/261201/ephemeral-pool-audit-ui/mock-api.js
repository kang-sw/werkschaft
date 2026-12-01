(function (root) {
  "use strict";

  // Simulated zero-disk-I/O RAM ring buffer backing:
  //   GET /api/ephemeral/calls
  //   GET /api/ephemeral/calls/<id>
  //   /rail/events (event: "ephemeral-calls")
  var CAPACITY = 16;
  var now = Date.now();

  var INITIAL_CALLS = [
    {
      id: "ep_01jf9b1k2a",
      seq: 31,
      status: "running",
      attribution: {
        role: "supervisor·s1",
        caller_family: "supervisor-stage1",
        purpose: "워커 스톨 1차 분류 (Triage)",
        tier: "small",
        owning_session: "ws-lead #04",
        is_current_session: true,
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
        created_at: now - 2400,
        started_at: now - 2180,
        ended_at: null,
        queued_ms: 220,
        exec_ms: 2180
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
      stored_trunc: null,
      _autoFinishMs: 7500,
      _autoOutcome: {
        status: "succeeded",
        output: '{\n  "decision": "healthy",\n  "confidence": 0.93,\n  "reason": "go test suite progressing normally; no deadlock detected."\n}',
        usage: { input_tokens: 1420, output_tokens: 210, cached_tokens: 512, total_tokens: 1630 }
      }
    },
    {
      id: "ep_01jf9b1h8z",
      seq: 30,
      status: "running",
      attribution: {
        role: "compaction",
        caller_family: "compaction-summary",
        purpose: "세션 컨텍스트 컴팩션 요약",
        tier: "medium",
        owning_session: "ws-worker-03",
        is_current_session: false,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "agy",
        model: "gemini-3-flash",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 1600,
        started_at: now - 1420,
        ended_at: null,
        queued_ms: 180,
        exec_ms: 1420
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
      stored_trunc: null,
      _autoFinishMs: 9800,
      _autoOutcome: {
        status: "succeeded",
        output: "## Compaction Summary\n- Verified `internal/mcp/ephemeral_routes.go` handlers.\n- Remaining: wire `/rail/events` `ephemeral-calls` SSE fan-out.",
        usage: { input_tokens: 4820, output_tokens: 184, cached_tokens: 1024, total_tokens: 5004 }
      }
    },
    {
      id: "ep_01jf9a9e4m",
      seq: 29,
      status: "failed",
      attribution: {
        role: "tier-router",
        caller_family: "tier-router",
        purpose: "동적 티어 라우팅 분류 (JSON Schema)",
        tier: "classifier",
        owning_session: "ws-lead #04",
        is_current_session: true,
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
      id: "ep_01jf9a7x9k",
      seq: 28,
      status: "succeeded",
      attribution: {
        role: "companion",
        caller_family: "companion-director",
        purpose: "컴패니언 턴 연출 디렉팅",
        tier: "director",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "BoundedRotation",
        rotation_turn: 4,
        rotation_limit: 8
      },
      runtime: {
        harness: "claude",
        model: "claude-sonnet-4.5",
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
      id: "ep_01jf9a5p7b",
      seq: 27,
      status: "timed_out",
      attribution: {
        role: "supervisor·s2",
        caller_family: "supervisor-stage2",
        purpose: "워커 교착 심층 에스컬레이션",
        tier: "medium",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "claude",
        model: "claude-haiku-4.5",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 165000,
        started_at: now - 164690,
        ended_at: now - 104690,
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
      id: "ep_01jf9a2z1a",
      seq: 26,
      status: "succeeded",
      attribution: {
        role: "compaction",
        caller_family: "compaction-summary",
        purpose: "대형 빌드 로그 압축 요약",
        tier: "medium",
        owning_session: "ws-worker-01",
        is_current_session: false,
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
        created_at: now - 230000,
        started_at: now - 229820,
        ended_at: now - 226110,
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
      seq: 25,
      status: "cancelled",
      attribution: {
        role: "supervisor·s1",
        caller_family: "supervisor-stage1",
        purpose: "워커 스톨 1차 분류 (Triage)",
        tier: "small",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "werk",
        model: "qwen3-30b-a3b",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 340000,
        started_at: now - 339810,
        ended_at: now - 339190,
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
      seq: 24,
      status: "succeeded",
      attribution: {
        role: "tier-router",
        caller_family: "tier-router",
        purpose: "동적 티어 라우팅 분류 (JSON Schema)",
        tier: "classifier",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "claude",
        model: "claude-haiku-4.5",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 480000,
        started_at: now - 479890,
        ended_at: now - 479120,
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
    },
    {
      id: "ep_01jf99m51p",
      seq: 23,
      status: "succeeded",
      attribution: {
        role: "companion",
        caller_family: "companion-director",
        purpose: "컴패니언 턴 연출 디렉팅",
        tier: "director",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "BoundedRotation",
        rotation_turn: 3,
        rotation_limit: 8
      },
      runtime: {
        harness: "claude",
        model: "claude-sonnet-4.5",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 620000,
        started_at: now - 619860,
        ended_at: now - 617950,
        queued_ms: 140,
        exec_ms: 1910
      },
      usage: {
        input_tokens: 2910,
        output_tokens: 188,
        cached_tokens: 1640,
        total_tokens: 3098
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt:
        "You are companion-director running in BoundedRotation mode (max 8 turns before fresh worker rotation).",
      prompt:
        "rotation_turn: 3/8 (context retained from turns 1..2)\nevent: phase_transition\nactive_phase: tool_exec",
      output: '{"mood":"attentive","pose":"lean_in","caption":"빌드 결과 확인 중","ttl_ms":3500}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf99g12r",
      seq: 22,
      status: "succeeded",
      attribution: {
        role: "supervisor·s1",
        caller_family: "supervisor-stage1",
        purpose: "워커 스톨 1차 분류 (Triage)",
        tier: "small",
        owning_session: "ws-worker-02",
        is_current_session: false,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "agy",
        model: "gemini-3-flash-lite",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 820000,
        started_at: now - 819870,
        ended_at: now - 819240,
        queued_ms: 130,
        exec_ms: 630
      },
      usage: {
        input_tokens: 610,
        output_tokens: 42,
        cached_tokens: 0,
        total_tokens: 652
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt: "You are supervisor-stage1, a stateless one-shot worker triage classifier.",
      prompt: "worker_id: agy-worker-02\nidle_seconds: 51",
      output: '{"decision":"healthy","confidence":0.97,"reason":"Streaming output active."}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf99a08x",
      seq: 21,
      status: "succeeded",
      attribution: {
        role: "tier-router",
        caller_family: "tier-router",
        purpose: "동적 티어 라우팅 분류 (JSON Schema)",
        tier: "classifier",
        owning_session: "ws-worker-01",
        is_current_session: false,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "werk",
        model: "gpt-5.4-mini",
        effort: "low"
      },
      lifecycle: {
        created_at: now - 960000,
        started_at: now - 959850,
        ended_at: now - 959010,
        queued_ms: 150,
        exec_ms: 840
      },
      usage: {
        input_tokens: 940,
        output_tokens: 55,
        cached_tokens: 0,
        total_tokens: 995
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt: "Classify incoming task complexity into small|medium|large|xlarge.",
      prompt: "task_title: Wire SSE ephemeral-calls event payload\nfiles_touched: 2",
      output: '{"tier":"medium","rationale":"Crosses backend SSE broadcaster and shell subscription."}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    },
    {
      id: "ep_01jf99244v",
      seq: 20,
      status: "succeeded",
      attribution: {
        role: "supervisor·s2",
        caller_family: "supervisor-stage2",
        purpose: "워커 교착 심층 에스컬레이션",
        tier: "medium",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: {
        harness: "claude",
        model: "claude-haiku-4.5",
        effort: "medium"
      },
      lifecycle: {
        created_at: now - 1150000,
        started_at: now - 1149740,
        ended_at: now - 1146890,
        queued_ms: 260,
        exec_ms: 2850
      },
      usage: {
        input_tokens: 2150,
        output_tokens: 140,
        cached_tokens: 1024,
        total_tokens: 2290
      },
      flags: {
        redacted: false,
        truncated: false,
        has_raw_rejected: false
      },
      system_prompt: "You are supervisor-stage2. Diagnose deadlock or stalled subprocess root cause.",
      prompt: "worker_id: codex-worker-01\nstage1_verdict: escalate_stage2\nstalled_duration_s: 190",
      output: '{"action":"steer","reason":"Subprocess waiting on interactive pager; send non-interactive flag."}',
      raw_rejected_output: "",
      error: null,
      redactions: [],
      stored_trunc: null
    }
  ];

  var state = {
    capacity: CAPACITY,
    nextSeq: 32,
    evictedCount: 19,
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

  function isOnStatus(st) {
    return st === "running" || st === "starting" || st === "queued";
  }

  function buildSnapshot() {
    var on = 0;
    for (var i = 0; i < state.calls.length; i++) {
      if (isOnStatus(state.calls[i].status)) on++;
    }
    return {
      capacity: state.capacity,
      on_count: on,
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
        // ignore listener failure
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

  function scheduleFinish(rec, delayMs, outcome) {
    setTimeout(function () {
      var cur = findCall(rec.id);
      if (!cur || !isOnStatus(cur.status)) return;
      cur.status = outcome.status;
      cur.lifecycle.ended_at = Date.now();
      cur.lifecycle.exec_ms = outcome.reportedExecMs || (cur.lifecycle.ended_at - (cur.lifecycle.started_at || cur.lifecycle.created_at));
      if (outcome.output) cur.output = outcome.output;
      if (outcome.raw_rejected_output) cur.raw_rejected_output = outcome.raw_rejected_output;
      if (outcome.error) cur.error = cloneObj(outcome.error);
      if (outcome.usage) cur.usage = cloneObj(outcome.usage);
      emitEvent("completed", cur.id);
    }, delayMs);
  }

  // Schedule auto-completion for initial seed ON records so badge ticks 2 -> 1 -> 0 naturally
  state.calls.forEach(function (c) {
    if (c._autoFinishMs && c._autoOutcome) {
      scheduleFinish(c, c._autoFinishMs, c._autoOutcome);
      delete c._autoFinishMs;
      delete c._autoOutcome;
    }
  });

  function buildTemplate(kind, seq, variant) {
    var ts = Date.now();
    if (kind === "oneshot") {
      var roles = [
        {
          role: "supervisor·s1",
          family: "supervisor-stage1",
          purpose: "워커 스톨 1차 분류 (Triage)",
          tier: "small",
          harness: "codex",
          model: "gpt-5.4-mini",
          effort: "low",
          session: "ws-lead #04",
          isCur: true,
          out: '{\n  "decision": "healthy",\n  "confidence": 0.95,\n  "reason": "Verification command actively writing stdout."\n}',
          usage: { input_tokens: 780, output_tokens: 64, cached_tokens: 256, total_tokens: 844 }
        },
        {
          role: "compaction",
          family: "compaction-summary",
          purpose: "세션 컨텍스트 컴팩션 요약",
          tier: "medium",
          harness: "agy",
          model: "gemini-3-flash",
          effort: "low",
          session: "ws-worker-05",
          isCur: false,
          redacted: true,
          truncated: true,
          out: "## Compacted Context\n- Updated `EphemeralPool.Execute` ring buffer telemetry.\n- Secret key masked before storage.",
          usage: { input_tokens: 6420, output_tokens: 290, cached_tokens: 0, total_tokens: 6710 }
        },
        {
          role: "companion",
          family: "companion-director",
          purpose: "컴패니언 턴 연출 디렉팅",
          tier: "director",
          harness: "claude",
          model: "claude-sonnet-4.5",
          effort: "medium",
          session: "ws-lead #04",
          isCur: true,
          rotation: [5, 8],
          out: '{"mood":"engaged","pose":"glance_right","caption":"실시간 링 버퍼 갱신됨","ttl_ms":3800}',
          usage: { input_tokens: 3560, output_tokens: 192, cached_tokens: 2100, total_tokens: 3752 }
        },
        {
          role: "tier-router",
          family: "tier-router",
          purpose: "동적 티어 라우팅 분류 (JSON Schema)",
          tier: "classifier",
          harness: "werk",
          model: "gpt-5.4-mini",
          effort: "low",
          session: "ws-worker-02",
          isCur: false,
          out: '{"tier":"small","rationale":"Single-file UI helper refactor."}',
          usage: { input_tokens: 710, output_tokens: 44, cached_tokens: 0, total_tokens: 754 }
        }
      ];
      var pick = roles[(variant || 0) % roles.length];
      return {
        id: randomId(),
        seq: seq,
        status: "queued",
        attribution: {
          role: pick.role,
          caller_family: pick.family,
          purpose: pick.purpose,
          tier: pick.tier,
          owning_session: pick.session,
          is_current_session: pick.isCur,
          context_mode: pick.rotation ? "BoundedRotation" : "PureOneShot",
          rotation_turn: pick.rotation ? pick.rotation[0] : null,
          rotation_limit: pick.rotation ? pick.rotation[1] : null
        },
        runtime: { harness: pick.harness, model: pick.model, effort: pick.effort },
        lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
        usage: null,
        flags: { redacted: !!pick.redacted, truncated: !!pick.truncated, has_raw_rejected: false },
        system_prompt: "Stateless EphemeralPool.Execute call (" + pick.family + "). Follow structured output contract.",
        prompt: pick.redacted
          ? "session: " + pick.session + "\nAPI_SECRET=***\ndiff_head:\n+ EphemeralPool.Execute hook\ndiff_tail:\n+ RingBuffer capacity " + CAPACITY
          : "session: " + pick.session + "\nseq: #" + seq + "\ntrigger: live_simulation",
        output: "",
        raw_rejected_output: "",
        error: null,
        redactions: pick.redacted ? [{ field: "prompt", offset: 28, rule: "api_key", length: 34, count: 1 }] : [],
        stored_trunc: pick.truncated ? { prompt: { original_bytes: 18420, head_bytes: 96, tail_bytes: 88 } } : null,
        _simTarget: {
          status: "succeeded",
          execDuration: 1700 + ((variant || 0) % 3) * 650,
          output: pick.out,
          usage: pick.usage
        }
      };
    }

    if (kind === "schema_error") {
      return {
        id: randomId(),
        seq: seq,
        status: "queued",
        attribution: {
          role: "tier-router",
          caller_family: "tier-router",
          purpose: "동적 티어 라우팅 분류 (JSON Schema)",
          tier: "classifier",
          owning_session: "ws-lead #04",
          is_current_session: true,
          context_mode: "PureOneShot",
          rotation_turn: null,
          rotation_limit: null
        },
        runtime: { harness: "claude", model: "claude-haiku-4.5", effort: "low" },
        lifecycle: { created_at: ts, started_at: null, ended_at: null, queued_ms: 0, exec_ms: null },
        usage: null,
        flags: { redacted: false, truncated: false, has_raw_rejected: true },
        system_prompt:
          "Return strict JSON matching {\"tier\":\"small|medium|large|xlarge\",\"rationale\":\"string\"}.",
        prompt:
          "task_title: Live simulation schema validation test\nscope: ephemeral matrix grid + audit popup",
        output: "",
        raw_rejected_output: "",
        error: null,
        redactions: [],
        stored_trunc: null,
        _simTarget: {
          status: "failed",
          execDuration: 1500,
          raw_rejected_output: '{"tier": "XL", "reason": "Cross-module SSE + floating audit window"}',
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
        role: "supervisor·s2",
        caller_family: "supervisor-stage2",
        purpose: "워커 교착 심층 에스컬레이션",
        tier: "medium",
        owning_session: "ws-lead #04",
        is_current_session: true,
        context_mode: "PureOneShot",
        rotation_turn: null,
        rotation_limit: null
      },
      runtime: { harness: "claude", model: "claude-haiku-4.5", effort: "medium" },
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
        status: "timed_out",
        execDuration: 2600,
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

  // Live ticking timer for running / queued entries
  setInterval(function () {
    var changed = false;
    var t = Date.now();
    for (var i = 0; i < state.calls.length; i++) {
      var c = state.calls[i];
      if (c.status === "running" && c.lifecycle.started_at) {
        c.lifecycle.exec_ms = t - c.lifecycle.started_at;
        changed = true;
      } else if ((c.status === "queued" || c.status === "starting") && c.lifecycle.created_at) {
        c.lifecycle.queued_ms = t - c.lifecycle.created_at;
        changed = true;
      }
    }
    if (changed) emitEvent("tick", null);
  }, 250);

  function launchOne(kind, variant, queueDelay) {
    var seq = state.nextSeq++;
    var rec = buildTemplate(kind, seq, variant);
    var target = rec._simTarget;
    delete rec._simTarget;
    pushToRing(rec);
    emitEvent("created", rec.id);

    setTimeout(function () {
      var cur = findCall(rec.id);
      if (!cur || !isOnStatus(cur.status)) return;
      cur.status = "starting";
      cur.lifecycle.queued_ms = Date.now() - cur.lifecycle.created_at;
      emitEvent("updated", cur.id);

      setTimeout(function () {
        var runCur = findCall(rec.id);
        if (!runCur || !isOnStatus(runCur.status)) return;
        runCur.status = "running";
        runCur.lifecycle.started_at = Date.now();
        runCur.lifecycle.queued_ms = runCur.lifecycle.started_at - runCur.lifecycle.created_at;
        runCur.lifecycle.exec_ms = 0;
        emitEvent("updated", runCur.id);

        scheduleFinish(runCur, target.execDuration, target);
      }, 220);
    }, queueDelay || 280);

    return rec.id;
  }

  var api = {
    listCalls: function () {
      return Promise.resolve(buildSnapshot());
    },

    getCall: function (id) {
      var rec = findCall(id);
      if (!rec) {
        return Promise.reject({ status: 404, message: "링 버퍼에서 퇴출되었거나 찾을 수 없습니다." });
      }
      return Promise.resolve(cloneObj(rec));
    },

    subscribe: function (fn) {
      if (typeof fn !== "function") return function () {};
      state.listeners.push(fn);
      return function () {
        state.listeners = state.listeners.filter(function (x) { return x !== fn; });
      };
    },

    simulate: function (kind) {
      if (kind === "burst") {
        var ids = [];
        for (var i = 0; i < 6; i++) {
          (function (idx) {
            setTimeout(function () {
              var k = idx === 4 ? "schema_error" : "oneshot";
              launchOne(k, idx, 220 + idx * 90);
            }, idx * 140);
          })(i);
        }
        return ids;
      }
      return launchOne(kind, Math.floor(Math.random() * 4), 260);
    },

    cancelCall: function (id) {
      var cur = findCall(id);
      if (!cur || !isOnStatus(cur.status)) return Promise.resolve(false);
      var ts = Date.now();
      cur.status = "cancelled";
      cur.lifecycle.ended_at = ts;
      if (cur.lifecycle.started_at) cur.lifecycle.exec_ms = ts - cur.lifecycle.started_at;
      else cur.lifecycle.queued_ms = ts - cur.lifecycle.created_at;
      cur.error = {
        code: "USER_CANCELLED",
        message: "Audit Log 팝업에서 사용자가 호출을 중단했습니다.",
        async_cleanup: "비동기 정리 진행됨"
      };
      emitEvent("completed", cur.id);
      return Promise.resolve(true);
    }
  };

  root.MockEphemeralAPI = api;
})(window);
