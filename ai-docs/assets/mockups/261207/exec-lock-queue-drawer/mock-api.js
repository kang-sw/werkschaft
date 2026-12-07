// mock-api.js — Deterministic adapter layer mirroring Werkschaft Phase 3b Lock Queue & History HTTP/SSE contracts.
// Keeps fixture storage decoupled from UI rendering so production HTTP/SSE wiring can drop in cleanly.
(function (global) {
  "use strict";

  function deepClone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function delay(ms) {
    return new Promise(function (resolve) {
      setTimeout(resolve, ms);
    });
  }

  function createFixtures(scenario) {
    var now = Date.now();
    var m = 60 * 1000;
    var s = 1000;

    var baseProfiles = [
      {
        scope: "local",
        id: "local",
        label: "로컬",
        mode: "exclusive",
        capacity_note: "레인당 1슬롯 (exclusive)",
        status: "ready",
        keepalive_sec: null
      },
      {
        scope: "remote",
        id: "w5090",
        label: "원격 · w5090",
        mode: "ssh",
        capacity_note: "keepalive 60s · rsync/tar",
        status: "connected",
        keepalive_sec: 60
      }
    ];

    var baseHistory = [
      {
        attempt_id: "att-h-091",
        domain: "remote",
        profile: "w5090",
        lane: "default",
        outcome: "fetched",
        exit_code: 0,
        signal: null,
        command: "go test -race ./internal/wslock/... ./internal/execjob/...",
        cwd: "agents-plugin-tool",
        external: false,
        owner: {
          session_id: "sess-frolic",
          session_label: "frolic-suction-henchman",
          harness: "claude",
          worktree: "frolic-suction-henchman"
        },
        sync_dirs: ["agents-plugin-tool/internal/wslock", "agents-plugin-tool/internal/execjob"],
        fetch_paths: ["agents-plugin-tool/coverage-wslock.out", "agents-plugin-tool/test-results/wslock-junit.xml"],
        duration_ms: 102000,
        finished_at: now - 3 * m,
        reason: "정상 완료 및 아티팩트 2건 회수 완료"
      },
      {
        attempt_id: "att-h-090",
        domain: "remote",
        profile: "w5090",
        lane: "build",
        outcome: "failed",
        exit_code: 1,
        signal: null,
        command: "go test -v ./internal/wsdashboard -run TestLockQueueBrowser",
        cwd: "agents-plugin-tool",
        external: false,
        owner: {
          session_id: "sess-chowder",
          session_label: "chowder-pectin-wince",
          harness: "codex",
          worktree: "chowder-pectin-wince"
        },
        sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
        fetch_paths: ["agents-plugin-tool/test-results/playwright-trace.zip", "agents-plugin-tool/test-results/failure-screenshot.log"],
        duration_ms: 84000,
        finished_at: now - 8 * m,
        reason: "테스트 어설션 실패 (exit 1) — 실패 후에도 fetch_paths 2건 보존 회수됨"
      },
      {
        attempt_id: "att-h-089",
        domain: "local",
        profile: "",
        lane: "default",
        outcome: "timeout_124",
        exit_code: 124,
        signal: "SIGKILL",
        command: "npm run test:e2e -- --project=chromium",
        cwd: "agents-plugin-tool/frontend",
        external: false,
        owner: {
          session_id: "sess-frolic",
          session_label: "frolic-suction-henchman",
          harness: "claude",
          worktree: "frolic-suction-henchman"
        },
        sync_dirs: [],
        fetch_paths: ["agents-plugin-tool/frontend/test-results/last-report.json"],
        duration_ms: 600000,
        finished_at: now - 16 * m,
        reason: "상한 시간(10:00) 초과로 강제 종료(exit 124) · 로그 회수됨"
      },
      {
        attempt_id: "att-h-088",
        domain: "local",
        profile: "",
        lane: "build",
        outcome: "fenced",
        exit_code: 137,
        signal: "SIGKILL",
        command: "ws-mcp lock --lane build -- cargo test --workspace",
        cwd: ".",
        external: true,
        owner: null,
        sync_dirs: [],
        fetch_paths: [],
        duration_ms: 215000,
        finished_at: now - 27 * m,
        reason: "운영자 수동 펜싱 요청으로 프로세스 트리 강제 해제"
      },
      {
        attempt_id: "att-h-087",
        domain: "remote",
        profile: "w5090",
        lane: "default",
        outcome: "canceled",
        exit_code: null,
        signal: null,
        command: "go vet ./...",
        cwd: "agents-plugin-tool",
        external: false,
        owner: {
          session_id: "sess-clergyman",
          session_label: "clergyman-lushly-election",
          harness: "agy",
          worktree: "clergyman-lushly-election"
        },
        sync_dirs: ["agents-plugin-tool"],
        fetch_paths: [],
        duration_ms: 19000,
        finished_at: now - 39 * m,
        reason: "대기열 #2 상태에서 사용자 대기 취소"
      },
      {
        attempt_id: "att-h-086",
        domain: "local",
        profile: "",
        lane: "playwright",
        outcome: "completed",
        exit_code: 0,
        signal: null,
        command: "node frontend/build.mjs --install",
        cwd: "agents-plugin-tool",
        external: false,
        owner: {
          session_id: "sess-frolic",
          session_label: "frolic-suction-henchman",
          harness: "claude",
          worktree: "frolic-suction-henchman"
        },
        sync_dirs: [],
        fetch_paths: [],
        duration_ms: 14000,
        finished_at: now - 54 * m,
        reason: "정상 종료 (exit 0)"
      }
    ];

    if (scenario === "idle-history") {
      return {
        rev: 22,
        scenario: scenario,
        talert: null,
        alert: null,
        profiles: baseProfiles,
        active: [],
        queued: [],
        history: baseHistory.concat([
          {
            attempt_id: "att-h-085",
            domain: "remote",
            profile: "w5090",
            lane: "default",
            outcome: "completed",
            exit_code: 0,
            signal: null,
            command: "go test -race ./internal/mcp/...",
            cwd: "agents-plugin-tool",
            external: false,
            owner: {
              session_id: "sess-client",
              session_label: "client-error-colonial",
              harness: "pi-rpc",
              worktree: "client-error-colonial"
            },
            sync_dirs: ["agents-plugin-tool/internal/mcp"],
            fetch_paths: [],
            duration_ms: 78000,
            finished_at: now - 71 * m,
            reason: "정상 종료 (exit 0)"
          }
        ]),
        execJobs: [
          {
            id: "job-idle-ok",
            command: "node frontend/build.mjs --install",
            origin: "agent",
            state: "exited",
            exit_code: 0,
            async: true,
            started_at: now - 35 * s,
            ended_at: now - 4 * s,
            lock_state: "done",
            queue_position: 0,
            lock_lane: "playwright",
            lock_profile: "",
            lock_eta: null,
            lock_timeout_sec: 300
          }
        ]
      };
    }

    if (scenario === "fence-uac") {
      return {
        rev: 31,
        scenario: scenario,
        talert: "w5090 잠금 펜싱 응답 대기 · UAC 승격 확인 필요",
        alert: {
          code: "uac_elevation_required",
          title: "UAC 권한 승격 안내 (ERROR_ACCESS_DENIED)",
          message: "로컬 데몬(Medium-IL)이 관리자 권한 OpenSSH/하위 프로세스(PID 61420)를 직접 종료할 수 없습니다. 아래 명령을 관리자 권한 터미널에서 실행해 펜싱하세요.",
          guidance_cmd: "taskkill /F /T /PID 61420",
          target_lane: "default",
          target_pid: 61420
        },
        profiles: baseProfiles,
        active: [
          {
            attempt_id: "att-uac-local",
            domain: "local",
            profile: "",
            lane: "default",
            state: "suspect",
            command: "ws-mcp lock --lane default -- powershell -File scripts/install-service.ps1",
            cwd: "scripts",
            external: true,
            owner: null,
            pid: 61420,
            liveness: "elevated",
            seen_at: now - (8 * m + 42 * s),
            started_at: now - (8 * m + 42 * s),
            timeout_sec: 600,
            eta_sec: 180,
            heartbeat_age_sec: 74,
            sync_dirs: [],
            fetch_paths: [],
            fencing_timeout_sec: 20,
            fence_mode: "uac_error"
          },
          {
            attempt_id: "att-fence-remote",
            domain: "remote",
            profile: "w5090",
            lane: "build",
            state: "fencing",
            command: "go test -race ./internal/wsdashboard/... ./internal/mcp/...",
            cwd: "agents-plugin-tool",
            external: false,
            owner: {
              session_id: "sess-chowder",
              session_label: "chowder-pectin-wince",
              harness: "codex",
              worktree: "chowder-pectin-wince"
            },
            pid: 19402,
            liveness: "stale",
            seen_at: now - (5 * m + 18 * s),
            started_at: now - (5 * m + 18 * s),
            timeout_sec: 900,
            eta_sec: 300,
            heartbeat_age_sec: 68,
            sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
            fetch_paths: ["agents-plugin-tool/test-results/wsdashboard.xml"],
            fencing_timeout_sec: 90,
            fencing_elapsed_sec: 14,
            fence_mode: "remote_slow"
          }
        ],
        queued: [
          {
            attempt_id: "att-q-uac-1",
            domain: "remote",
            profile: "w5090",
            lane: "build",
            state: "queued",
            queue_position: 1,
            command: "go test ./internal/wsi18n/...",
            cwd: "agents-plugin-tool",
            external: false,
            owner: {
              session_id: "sess-frolic",
              session_label: "frolic-suction-henchman",
              harness: "claude",
              worktree: "frolic-suction-henchman"
            },
            pid: null,
            liveness: "waiting",
            seen_at: now - 38 * s,
            started_at: now - 38 * s,
            timeout_sec: 600,
            eta_sec: 120,
            sync_dirs: ["agents-plugin-tool/internal/wsi18n"],
            fetch_paths: []
          }
        ],
        history: baseHistory,
        execJobs: [
          {
            id: "job-q-uac-1",
            attempt_id: "att-q-uac-1",
            command: "go test ./internal/wsi18n/...",
            origin: "agent",
            state: "running",
            async: true,
            started_at: now - 38 * s,
            lock_state: "queued",
            queue_position: 1,
            lock_lane: "build",
            lock_profile: "w5090",
            lock_eta: "~2m",
            lock_timeout_sec: 600
          }
        ]
      };
    }

    // Scenario 1 (active-queued) and Scenario 4 (mobile-alert) share rich active + queued state;
    // mobile-alert adds an active #talert banner in #slot-bot-center to stress-test <=600px layout.
    var isMobileAlert = scenario === "mobile-alert";
    return {
      rev: 14,
      scenario: scenario,
      talert: isMobileAlert ? "원격 w5090 대기열 혼잡 (+3 대기)" : null,
      alert: null,
      profiles: baseProfiles,
      active: [
        {
          attempt_id: "att-local-1",
          domain: "local",
          profile: "",
          lane: "build",
          state: "running",
          command: "go vet ./internal/wsdashboard/... && node frontend/build.mjs",
          cwd: "agents-plugin-tool",
          external: false,
          owner: {
            session_id: "sess-frolic",
            session_label: "frolic-suction-henchman",
            harness: "claude",
            worktree: "frolic-suction-henchman"
          },
          pid: 48210,
          liveness: "alive",
          seen_at: now - (2 * m + 14 * s),
          started_at: now - (2 * m + 14 * s),
          timeout_sec: 600,
          eta_sec: 210,
          heartbeat_age_sec: 4,
          sync_dirs: [],
          fetch_paths: [],
          fencing_timeout_sec: 20,
          fence_mode: "normal"
        },
        {
          attempt_id: "att-remote-1",
          domain: "remote",
          profile: "w5090",
          lane: "default",
          state: "syncing",
          command: "go test -race ./internal/wslock/... ./internal/execjob/... ./internal/mcp/...",
          cwd: "agents-plugin-tool",
          external: false,
          owner: {
            session_id: "sess-chowder",
            session_label: "chowder-pectin-wince",
            harness: "codex",
            worktree: "chowder-pectin-wince"
          },
          pid: 19402,
          liveness: "alive",
          seen_at: now - (8 * m + 25 * s),
          started_at: now - (8 * m + 25 * s),
          timeout_sec: 600,
          eta_sec: 240,
          heartbeat_age_sec: 7,
          sync_dirs: ["agents-plugin-tool/internal/wslock", "agents-plugin-tool/internal/execjob"],
          fetch_paths: ["agents-plugin-tool/test-results/junit.xml"],
          fencing_timeout_sec: 90,
          fence_mode: "normal"
        }
      ],
      queued: [
        {
          attempt_id: "att-q-1",
          domain: "remote",
          profile: "w5090",
          lane: "default",
          state: "queued",
          queue_position: 1,
          command: "ws-mcp lock --profile w5090 --lane default -- go test -race ./internal/wsdashboard/...",
          cwd: "agents-plugin-tool",
          external: true,
          owner: null,
          pid: 55108,
          liveness: "waiting",
          seen_at: now - (1 * m + 12 * s),
          started_at: now - (1 * m + 12 * s),
          timeout_sec: 600,
          eta_sec: 300,
          sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
          fetch_paths: []
        },
        {
          attempt_id: "att-q-2",
          domain: "remote",
          profile: "w5090",
          lane: "default",
          state: "queued",
          queue_position: 2,
          command: "go test -race ./internal/wsdashboard/... ./internal/wsi18n/...",
          cwd: "agents-plugin-tool",
          external: false,
          owner: {
            session_id: "sess-frolic",
            session_label: "frolic-suction-henchman",
            harness: "claude",
            worktree: "frolic-suction-henchman"
          },
          pid: null,
          liveness: "waiting",
          seen_at: now - 46 * s,
          started_at: now - 46 * s,
          timeout_sec: 600,
          eta_sec: 240,
          sync_dirs: ["agents-plugin-tool/internal/wsdashboard", "agents-plugin-tool/internal/wsi18n"],
          fetch_paths: ["agents-plugin-tool/test-results/wsdashboard-junit.xml"]
        },
        {
          attempt_id: "att-q-3",
          domain: "local",
          profile: "",
          lane: "build",
          state: "queued",
          queue_position: 1,
          command: "GOOS=windows go vet ./internal/wsdashboard/...",
          cwd: "agents-plugin-tool",
          external: false,
          owner: {
            session_id: "sess-clergyman",
            session_label: "clergyman-lushly-election",
            harness: "agy",
            worktree: "clergyman-lushly-election"
          },
          pid: null,
          liveness: "waiting",
          seen_at: now - 19 * s,
          started_at: now - 19 * s,
          timeout_sec: 300,
          eta_sec: 90,
          sync_dirs: [],
          fetch_paths: []
        }
      ],
      history: baseHistory,
      execJobs: [
        {
          id: "job-run-local",
          attempt_id: "att-local-1",
          command: "go vet ./internal/wsdashboard/... && node frontend/build.mjs",
          origin: "agent",
          state: "running",
          async: true,
          started_at: now - (2 * m + 14 * s),
          lock_state: "running",
          queue_position: 0,
          lock_lane: "build",
          lock_profile: "",
          lock_eta: "~3m",
          lock_timeout_sec: 600
        },
        {
          id: "job-q-2",
          attempt_id: "att-q-2",
          command: "go test -race ./internal/wsdashboard/... ./internal/wsi18n/...",
          origin: "agent",
          state: "running",
          async: true,
          started_at: now - 46 * s,
          lock_state: "queued",
          queue_position: 2,
          lock_lane: "default",
          lock_profile: "w5090",
          lock_eta: "~4m",
          lock_timeout_sec: 600
        },
        {
          id: "job-ended-ok",
          command: "npm run build",
          origin: "user",
          state: "exited",
          exit_code: 0,
          async: true,
          started_at: now - (3 * m + 20 * s),
          ended_at: now - 5 * s,
          lock_state: "done",
          queue_position: 0,
          lock_lane: "",
          lock_profile: "",
          lock_eta: null,
          lock_timeout_sec: null
        }
      ]
    };
  }

  function createMockLockApi() {
    var store = createFixtures("active-queued");
    var listeners = [];
    var fencingInFlight = Object.create(null);

    function computeSummary() {
      var held = store.active.length;
      var queued = store.queued.length;
      var remoteHeld = store.active.filter(function (item) { return item.domain === "remote"; }).length;
      var remoteQueued = store.queued.filter(function (item) { return item.domain === "remote"; }).length;
      var hasFence = store.active.some(function (item) { return item.state === "fencing"; });
      var hasSuspect = store.active.some(function (item) { return item.state === "suspect"; });
      var hasAlert = !!store.alert;
      return {
        rev: store.rev,
        held: held,
        live: held,
        queued: queued,
        remote: remoteHeld,
        remote_queued: remoteQueued,
        has_fence: hasFence,
        has_suspect: hasSuspect,
        has_alert: hasAlert
      };
    }

    function emit(kind, extra) {
      store.rev += 1;
      var summary = computeSummary();
      listeners.forEach(function (fn) {
        try {
          fn({
            type: kind,
            locks: summary,
            extra: extra || null
          });
        } catch (err) {
          // Ignore subscriber errors in mock bus
        }
      });
    }

    function renumberLane(domain, profile, lane) {
      var pos = 1;
      store.queued.forEach(function (q) {
        if (q.domain === domain && (q.profile || "") === (profile || "") && q.lane === lane) {
          q.queue_position = pos++;
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === q.attempt_id) {
              j.queue_position = q.queue_position;
            }
          });
        }
      });
    }

    function promoteNextInLane(domain, profile, lane) {
      var idx = store.queued.findIndex(function (q) {
        return q.domain === domain && (q.profile || "") === (profile || "") && q.lane === lane;
      });
      if (idx < 0) return null;
      var next = store.queued.splice(idx, 1)[0];
      var now = Date.now();
      next.state = next.domain === "remote" && next.sync_dirs && next.sync_dirs.length ? "syncing" : "running";
      next.queue_position = 0;
      next.pid = next.pid || (next.domain === "remote" ? 21840 : 49812);
      next.liveness = "alive";
      next.seen_at = now;
      next.started_at = now;
      next.heartbeat_age_sec = 1;
      next.fencing_timeout_sec = next.domain === "remote" ? 90 : 20;
      next.fence_mode = "normal";
      store.active.push(next);
      store.execJobs.forEach(function (j) {
        if (j.attempt_id === next.attempt_id) {
          j.lock_state = "running";
          j.queue_position = 0;
          j.started_at = now;
        }
      });
      renumberLane(domain, profile, lane);
      return next;
    }

    return {
      subscribe: function (fn) {
        listeners.push(fn);
        return function () {
          listeners = listeners.filter(function (item) { return item !== fn; });
        };
      },

      loadScenario: function (scenarioName) {
        fencingInFlight = Object.create(null);
        store = createFixtures(scenarioName || "active-queued");
        var summary = computeSummary();
        listeners.forEach(function (fn) {
          fn({ type: "scenario", locks: summary, scenario: store.scenario });
        });
        return this.getLocks();
      },

      getMeta: function () {
        return {
          scenario: store.scenario,
          talert: store.talert,
          rev: store.rev
        };
      },

      // Models GET /api/locks
      getLocks: function () {
        return delay(90).then(function () {
          return deepClone({
            rev: store.rev,
            summary: computeSummary(),
            profiles: store.profiles,
            alert: store.alert,
            active: store.active,
            queued: store.queued
          });
        });
      },

      // Models GET /api/locks/history
      getHistory: function (params) {
        var opts = params || {};
        return delay(70).then(function () {
          var scope = opts.scope || "all";
          var q = String(opts.q || "").trim().toLowerCase();
          var items = store.history.filter(function (entry) {
            if (scope === "local" && entry.domain !== "local") return false;
            if (scope === "remote" && entry.domain !== "remote") return false;
            if (scope === "failed" && entry.outcome !== "failed" && entry.outcome !== "timeout_124" && entry.outcome !== "fenced") {
              return false;
            }
            if (q) {
              var hay = [
                entry.lane,
                entry.profile,
                entry.command,
                entry.cwd,
                entry.reason,
                entry.owner ? entry.owner.session_label : "외부 cli"
              ].join(" ").toLowerCase();
              if (hay.indexOf(q) < 0) return false;
            }
            return true;
          });
          return deepClone({
            rev: store.rev,
            cap: 100,
            total: store.history.length,
            count: items.length,
            items: items
          });
        });
      },

      // Models POST /api/locks/fence { domain, lane, profile, attempt_id }
      fenceLock: function (payload) {
        var req = payload || {};
        var idx = store.active.findIndex(function (item) {
          return item.attempt_id === req.attempt_id ||
            (item.domain === req.domain && (item.profile || "") === (req.profile || "") && item.lane === req.lane);
        });
        if (idx < 0) {
          return delay(180).then(function () {
            return {
              ok: false,
              code: "already_released",
              error: "대상 잠금이 이미 해제되었거나 종료되었습니다."
            };
          });
        }
        var target = store.active[idx];
        if (fencingInFlight[target.attempt_id]) {
          return delay(120).then(function () {
            return {
              ok: false,
              code: "fence_in_progress",
              error: "이미 펜싱 요청이 진행 중입니다."
            };
          });
        }

        var prevState = target.state;
        target.state = "fencing";
        target.fencing_elapsed_sec = target.fencing_elapsed_sec || 0;
        fencingInFlight[target.attempt_id] = true;
        emit("locks");

        var waitMs = target.fence_mode === "uac_error" ? 650 : (target.domain === "remote" ? 2100 : 950);
        return delay(waitMs).then(function () {
          delete fencingInFlight[target.attempt_id];
          var curIdx = store.active.findIndex(function (item) { return item.attempt_id === target.attempt_id; });
          if (curIdx < 0) {
            return { ok: false, code: "already_released", error: "대상 잠금이 대기 중 종료되었습니다." };
          }
          var cur = store.active[curIdx];

          if (cur.fence_mode === "uac_error") {
            cur.state = prevState === "fencing" ? "suspect" : prevState;
            store.alert = {
              code: "uac_elevation_required",
              title: "UAC 권한 승격 안내 (ERROR_ACCESS_DENIED)",
              message: "Windows ERROR_ACCESS_DENIED: Medium-IL 로컬 데몬이 High-IL 프로세스(PID " + cur.pid + ")를 종료할 권한이 없습니다. 관리자 권한 터미널에서 직접 종료하세요.",
              guidance_cmd: "taskkill /F /T /PID " + cur.pid,
              target_lane: cur.lane,
              target_pid: cur.pid
            };
            emit("locks");
            return {
              ok: false,
              code: "uac_elevation_required",
              error: store.alert.message,
              guidance_cmd: store.alert.guidance_cmd
            };
          }

          // Scenario 3 remote_slow: demonstrate a 90s remote fence timeout once, then allow retry to succeed!
          if (cur.fence_mode === "remote_slow") {
            cur.fence_mode = "normal";
            cur.state = "suspect";
            store.alert = {
              code: "fence_timeout",
              title: "원격 펜싱 응답 시간 초과 (90s)",
              message: "w5090 원격 워커의 프로세스 트리 회수 응답이 90초 내에 도착하지 않았습니다. SSH 연결 상태 확인 후 다시 펜싱할 수 있습니다.",
              guidance_cmd: "ssh w5090 \"ws-mcp lock fence --lane " + cur.lane + "\"",
              target_lane: cur.lane,
              target_pid: cur.pid
            };
            emit("locks");
            return {
              ok: false,
              code: "fence_timeout",
              error: store.alert.message
            };
          }

          // Success: move fenced holder into history and promote next waiter in lane
          store.active.splice(curIdx, 1);
          var now = Date.now();
          store.history.unshift({
            attempt_id: cur.attempt_id,
            domain: cur.domain,
            profile: cur.profile || "",
            lane: cur.lane,
            outcome: "fenced",
            exit_code: 137,
            signal: "SIGKILL",
            command: cur.command,
            cwd: cur.cwd,
            external: !!cur.external,
            owner: cur.owner ? deepClone(cur.owner) : null,
            sync_dirs: cur.sync_dirs || [],
            fetch_paths: cur.fetch_paths || [],
            duration_ms: Math.max(1000, now - cur.started_at),
            finished_at: now,
            reason: "대시보드 1-클릭 수동 펜싱으로 강제 해제 완료"
          });
          if (store.history.length > 100) store.history.length = 100;
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === cur.attempt_id) {
              j.state = "stopped";
              j.ended_at = now;
              j.lock_state = "fenced";
            }
          });
          var promoted = promoteNextInLane(cur.domain, cur.profile || "", cur.lane);
          store.alert = null;
          emit("locks", { fenced: cur.attempt_id, promoted: promoted ? promoted.attempt_id : null });
          return {
            ok: true,
            fenced_attempt_id: cur.attempt_id,
            promoted_attempt_id: promoted ? promoted.attempt_id : null
          };
        });
      },

      // Models POST /api/locks/cancel { domain, lane, profile, attempt_id }
      cancelWaiter: function (payload) {
        var req = payload || {};
        return delay(380).then(function () {
          var idx = store.queued.findIndex(function (q) { return q.attempt_id === req.attempt_id; });
          if (idx < 0) {
            return {
              ok: false,
              code: "not_found",
              error: "대기 항목을 찾을 수 없거나 이미 실행이 시작되었습니다."
            };
          }
          var waiter = store.queued[idx];
          if (waiter.external) {
            return {
              ok: false,
              code: "not_cancelable",
              error: "외부 CLI(ws-mcp lock) 대기열은 데몬에서 취소할 수 없습니다."
            };
          }
          store.queued.splice(idx, 1);
          var now = Date.now();
          store.history.unshift({
            attempt_id: waiter.attempt_id,
            domain: waiter.domain,
            profile: waiter.profile || "",
            lane: waiter.lane,
            outcome: "canceled",
            exit_code: null,
            signal: null,
            command: waiter.command,
            cwd: waiter.cwd,
            external: false,
            owner: waiter.owner ? deepClone(waiter.owner) : null,
            sync_dirs: waiter.sync_dirs || [],
            fetch_paths: [],
            duration_ms: Math.max(1000, now - waiter.started_at),
            finished_at: now,
            reason: "대기열 #" + waiter.queue_position + " 상태에서 사용자 대기 취소"
          });
          if (store.history.length > 100) store.history.length = 100;
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === waiter.attempt_id) {
              j.state = "stopped";
              j.ended_at = now;
              j.lock_state = "canceled";
            }
          });
          renumberLane(waiter.domain, waiter.profile || "", waiter.lane);
          emit("execjobs", { canceled: waiter.attempt_id });
          return {
            ok: true,
            canceled_attempt_id: waiter.attempt_id
          };
        });
      },

      clearHistory: function () {
        return delay(160).then(function () {
          store.history = [];
          emit("locks");
          return { ok: true };
        });
      },

      dismissAlert: function () {
        store.alert = null;
        emit("locks");
        return Promise.resolve({ ok: true });
      },

      // Models GET /s/<id>/exec/jobs
      getExecJobs: function () {
        return delay(40).then(function () {
          return deepClone({
            rev: store.rev,
            jobs: store.execJobs
          });
        });
      },

      // Simulates an incoming SSE progression (syncing -> fetching -> completed -> next waiter promoted)
      simulateStep: function () {
        var now = Date.now();
        var syncing = store.active.find(function (a) { return a.state === "syncing"; });
        if (syncing) {
          syncing.state = "running";
          syncing.seen_at = now - 5 * m;
          emit("locks");
          return Promise.resolve("원격 동기화 완료 → 실행 중 전환");
        }
        var running = store.active.find(function (a) { return a.state === "running" && a.domain === "remote" && a.fetch_paths && a.fetch_paths.length; });
        if (running) {
          running.state = "fetching";
          emit("locks");
          return Promise.resolve("실행 완료 → fetch_paths 회수 중 전환");
        }
        if (store.active.length > 0) {
          var done = store.active.shift();
          var hasFetch = done.fetch_paths && done.fetch_paths.length > 0;
          store.history.unshift({
            attempt_id: done.attempt_id,
            domain: done.domain,
            profile: done.profile || "",
            lane: done.lane,
            outcome: hasFetch ? "fetched" : "completed",
            exit_code: 0,
            signal: null,
            command: done.command,
            cwd: done.cwd,
            external: !!done.external,
            owner: done.owner ? deepClone(done.owner) : null,
            sync_dirs: done.sync_dirs || [],
            fetch_paths: done.fetch_paths || [],
            duration_ms: Math.max(1000, now - done.started_at),
            finished_at: now,
            reason: hasFetch ? "정상 완료 및 아티팩트 " + done.fetch_paths.length + "건 회수 완료" : "정상 종료 (exit 0)"
          });
          if (store.history.length > 100) store.history.length = 100;
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === done.attempt_id) {
              j.state = "exited";
              j.exit_code = 0;
              j.ended_at = now;
              j.lock_state = "done";
            }
          });
          var promoted = promoteNextInLane(done.domain, done.profile || "", done.lane);
          emit("execjobs");
          return Promise.resolve(promoted ? "선행 작업 완료 → 다음 대기 작업 승격됨" : "활성 잠금 정상 완료 → 유휴 상태");
        }
        // If completely idle, enqueue a simulated job so reviewer can keep testing!
        var newId = "att-sim-" + String(now).slice(-4);
        store.active.push({
          attempt_id: newId,
          domain: "remote",
          profile: "w5090",
          lane: "default",
          state: "running",
          command: "go test -race ./internal/wslock/...",
          cwd: "agents-plugin-tool",
          external: false,
          owner: {
            session_id: "sess-frolic",
            session_label: "frolic-suction-henchman",
            harness: "claude",
            worktree: "frolic-suction-henchman"
          },
          pid: 24109,
          liveness: "alive",
          seen_at: now,
          started_at: now,
          timeout_sec: 600,
          eta_sec: 180,
          heartbeat_age_sec: 1,
          sync_dirs: ["agents-plugin-tool/internal/wslock"],
          fetch_paths: ["agents-plugin-tool/test-results/wslock-junit.xml"],
          fencing_timeout_sec: 90,
          fence_mode: "normal"
        });
        emit("locks");
        return Promise.resolve("새 원격 잠금 작업(w5090/default) 시작됨");
      }
    };
  }

  global.MockLockApi = createMockLockApi();
})(window);
