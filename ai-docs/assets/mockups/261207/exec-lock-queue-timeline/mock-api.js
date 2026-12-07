// mock-api.js — Deterministic adapter layer for Werkschaft Multi-Host Execution Slot 12h Timeline Modal (v4).
// Classic IIFE exposing window.MockLockTimelineApi; decoupled from UI rendering so real HTTP/SSE wiring drops in cleanly.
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

  function makeHosts(list) {
    var defs = {
      local: {
        id: "local",
        name: "Local PC",
        domain: "local",
        transport: "exclusive",
        status: "online",
        capacity: 2,
        note: "로컬 워크스테이션 · 2슬롯"
      },
      w5090: {
        id: "w5090",
        name: "w5090",
        domain: "remote",
        transport: "ssh",
        status: "connected",
        capacity: 4,
        note: "원격 SSH · keepalive 60s · rsync/tar"
      },
      "mac-m4": {
        id: "mac-m4",
        name: "mac-m4",
        domain: "remote",
        transport: "ssh-darwin",
        status: "connected",
        capacity: 2,
        note: "원격 macOS arm64 · 2슬롯"
      },
      "linux-ci": {
        id: "linux-ci",
        name: "linux-ci",
        domain: "remote",
        transport: "ssh",
        status: "connected",
        capacity: 4,
        note: "원격 Linux CI · 4슬롯"
      }
    };
    return list.map(function (id) { return deepClone(defs[id]); });
  }

  function buildBaseHistory(now, includeMultiHost) {
    var m = 60 * 1000;
    var h = 60 * m;

    function hist(id, hostId, slot, outcome, exitCode, agoStartM, durM, shortLabel, cmd, cwd, fetchPaths, reason, signal) {
      var finishedAt = now - Math.max(1, agoStartM - durM) * m;
      var startedAt = finishedAt - durM * m;
      return {
        attempt_id: id,
        host_id: hostId,
        slot: slot,
        outcome: outcome,
        exit_code: exitCode,
        signal: signal || null,
        short_label: shortLabel,
        command: cmd,
        cwd: cwd,
        started_at: startedAt,
        finished_at: finishedAt,
        duration_ms: durM * m,
        timeout_sec: outcome === "timeout_124" ? durM * 60 : Math.max(600, durM * 60 + 300),
        seen_at: finishedAt,
        sync_dirs: hostId === "local" ? [] : ["agents-plugin-tool/internal"],
        fetch_paths: fetchPaths || [],
        reason: reason
      };
    }

    var items = [
      // Recent 9h history on Local PC (Slot 1 & Slot 2)
      hist("h-loc1-1", "local", 1, "pass", 0, 48, 12, "frontend build", "node frontend/build.mjs --install", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-loc1-2", "local", 1, "timeout_124", 124, 155, 15, "playwright e2e", "npm run test:e2e -- --project=chromium", "agents-plugin-tool/frontend", ["agents-plugin-tool/frontend/test-results/last-report.json", "agents-plugin-tool/frontend/test-results/trace-slot1.zip"], "상한 15:00 초과로 강제 종료 (exit 124) · fetch_paths 2건 보장 회수됨", "SIGKILL"),
      hist("h-loc1-3", "local", 1, "pass", 0, 295, 18, "go test wsi18n", "go test -count=1 ./internal/wsi18n/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-loc1-4", "local", 1, "fail", 1, 445, 14, "eslint check", "npm run lint -- --max-warnings=0", "agents-plugin-tool/frontend", ["agents-plugin-tool/frontend/lint-errors.log"], "린트 규칙 위반 (exit 1) · fetch_paths 1건 회수됨"),
      hist("h-loc1-old", "local", 1, "pass", 0, 760, 22, "vite typecheck", "npx tsc --noEmit", "agents-plugin-tool/frontend", [], "정상 종료 (exit 0)"),

      hist("h-loc2-1", "local", 2, "pass", 0, 72, 16, "go vet all", "go vet ./...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-loc2-2", "local", 2, "fenced", 137, 210, 24, "cargo workspace", "ws-mcp lock -- cargo test --workspace", ".", [], "운영자 WsHoldConfirm 수동 펜싱으로 강제 해제 (SIGKILL)", "SIGKILL"),
      hist("h-loc2-3", "local", 2, "pass", 0, 365, 20, "dashboard css", "node scripts/check-tokens.mjs", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-loc2-4", "local", 2, "pass", 0, 505, 15, "schema gen", "go generate ./internal/mcp/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-loc2-old", "local", 2, "fail", 2, 920, 18, "mock verify", "node scripts/verify-mockups.mjs", ".", ["ai-docs/test-results/mockup-diff.log"], "스크립트 오류 (exit 2) · fetch_paths 1건 회수됨"),

      // Recent 9h history on w5090 (Slot 1..4) — keep Slot 1 history prior to 1h 46m active job
      hist("h-w1-1", "w5090", 1, "timeout_124", 124, 148, 10, "go test -race mcp", "go test -race ./internal/mcp/... ./internal/execjob/...", "agents-plugin-tool", ["agents-plugin-tool/test-results/mcp-race-stderr.log", "agents-plugin-tool/test-results/goroutine-dump.txt"], "상한 10:00 초과로 강제 종료 (exit 124) · fetch_paths 2건 보장 회수됨", "SIGKILL"),
      hist("h-w1-2", "w5090", 1, "pass", 0, 235, 22, "go test wsdashboard", "go test -race ./internal/wsdashboard/...", "agents-plugin-tool", ["agents-plugin-tool/test-results/wsdashboard-junit.xml"], "정상 완료 및 아티팩트 1건 회수 완료"),
      hist("h-w1-3", "w5090", 1, "pass", 0, 355, 26, "full race suite", "go test -race ./internal/wslock/... ./internal/wswhiteboard/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-w1-4", "w5090", 1, "pass", 0, 485, 19, "go build release", "GOOS=windows go build ./cmd/ws-mcp", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-w1-old", "w5090", 1, "pass", 0, 810, 30, "nightly bench", "go test -bench=. ./internal/wslock/...", "agents-plugin-tool", ["agents-plugin-tool/bench.txt"], "정상 완료 및 벤치마크 회수"),

      hist("h-w2-1", "w5090", 2, "fail", 1, 92, 14, "TestGalleryCursor", "go test -v ./internal/wswhiteboard -run TestGalleryCursor", "agents-plugin-tool", ["agents-plugin-tool/test-results/gallery-trace.zip", "agents-plugin-tool/test-results/failure.log"], "테스트 어설션 실패 (exit 1) · 실패 후에도 fetch_paths 2건 보존 회수됨"),
      hist("h-w2-2", "w5090", 2, "pass", 0, 240, 28, "go test wswhiteboard", "go test -race ./internal/wswhiteboard/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-w2-3", "w5090", 2, "pass", 0, 415, 24, "playwright chromium", "npx playwright test tests/timeline.spec.ts", "agents-plugin-tool/frontend", ["agents-plugin-tool/frontend/playwright-report/index.html"], "정상 완료"),
      hist("h-w2-old", "w5090", 2, "timeout_124", 124, 680, 15, "stress leak test", "go test -v ./internal/wsdashboard -run TestMemoryLeak", "agents-plugin-tool", ["agents-plugin-tool/test-results/heap-profile.pb.gz"], "상한 15:00 초과 (exit 124) · heap profile 회수됨", "SIGKILL"),

      hist("h-w3-1", "w5090", 3, "pass", 0, 118, 17, "go test wsdoc", "go test -race ./internal/wsdoc/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-w3-2", "w5090", 3, "fenced", 137, 275, 21, "stuck ssh rsync", "go test -race ./internal/wsremote/... -count=5", "agents-plugin-tool", ["agents-plugin-tool/test-results/partial-stdout.log"], "하트비트 정체로 WsHoldConfirm 수동 펜싱 · 부분 로그 회수됨", "SIGKILL"),
      hist("h-w3-3", "w5090", 3, "pass", 0, 450, 25, "integration suite", "go test ./internal/daemon/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),

      hist("h-w4-1", "w5090", 4, "pass", 0, 38, 16, "go test wslock", "go test -race ./internal/wslock/...", "agents-plugin-tool", ["agents-plugin-tool/test-results/wslock-junit.xml"], "정상 완료 및 JUnit XML 회수"),
      hist("h-w4-2", "w5090", 4, "pass", 0, 195, 19, "go vet + lint", "go vet ./... && staticcheck ./...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
      hist("h-w4-3", "w5090", 4, "fail", 1, 380, 15, "TestTierRouter", "go test -v ./internal/mcp -run TestTierRouter", "agents-plugin-tool", ["agents-plugin-tool/test-results/router-fail.log"], "라우터 스냅샷 불일치 (exit 1) · fetch_paths 회수됨"),
      hist("h-w4-old", "w5090", 4, "pass", 0, 1020, 32, "cold cache build", "go build -a ./...", "agents-plugin-tool", [], "정상 종료 (exit 0)")
    ];

    if (includeMultiHost) {
      items = items.concat([
        hist("h-mac1-1", "mac-m4", 1, "pass", 0, 64, 15, "darwin go test", "GOOS=darwin go test ./internal/launcher/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
        hist("h-mac1-2", "mac-m4", 1, "fail", 1, 225, 18, "codesign verify", "codesign --verify --deep dist/Werkschaft.app", "desktop", ["desktop/logs/codesign.log"], "서명 체인 검증 실패 (exit 1) · 로그 회수됨"),
        hist("h-mac2-1", "mac-m4", 2, "pass", 0, 130, 20, "arm64 electron", "npm run build:mac-arm64", "desktop", [], "정상 종료 (exit 0)"),
        hist("h-mac2-2", "mac-m4", 2, "timeout_124", 124, 340, 12, "notarize staple", "xcrun notarytool submit --wait", "desktop", ["desktop/logs/notarize-status.json"], "상한 12:00 초과 (exit 124) · 상태 JSON 회수됨", "SIGKILL"),

        hist("h-lin1-1", "linux-ci", 1, "pass", 0, 50, 14, "linux amd64 test", "go test -race ./internal/execjob/...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
        hist("h-lin1-2", "linux-ci", 1, "pass", 0, 260, 25, "docker e2e", "bash scripts/e2e-linux.sh", ".", [], "정상 종료 (exit 0)"),
        hist("h-lin2-1", "linux-ci", 2, "fenced", 137, 145, 20, "hung xvfb run", "xvfb-run npm run test:e2e", "agents-plugin-tool/frontend", ["agents-plugin-tool/frontend/xvfb-stderr.log"], "Xvfb 응답 정지로 수동 펜싱됨", "SIGKILL"),
        hist("h-lin2-2", "linux-ci", 2, "pass", 0, 390, 18, "tarball package", "bash scripts/package-plugin.sh", ".", [], "정상 종료 (exit 0)"),
        hist("h-lin3-1", "linux-ci", 3, "pass", 0, 88, 12, "go vet linux", "go vet ./...", "agents-plugin-tool", [], "정상 종료 (exit 0)"),
        hist("h-lin4-1", "linux-ci", 4, "fail", 1, 310, 16, "contract audit", "go test ./internal/wsflow/... -run TestContract", "agents-plugin-tool", ["agents-plugin-tool/test-results/contract.log"], "계약 테스트 실패 (exit 1) · 로그 회수됨")
      ]);
    }

    return items.sort(function (a, b) { return b.finished_at - a.finished_at; });
  }

  function createFixtures(scenario) {
    var now = Date.now();
    var m = 60 * 1000;
    var s = 1000;
    var key = scenario || "default";

    if (key === "idle") {
      return {
        rev: 58,
        scenario: key,
        talert: null,
        autoSelectId: null,
        hosts: makeHosts(["local", "w5090"]),
        active: [],
        queued: [],
        history: buildBaseHistory(now, false),
        execJobs: [
          {
            id: "job-idle-0",
            command: "node frontend/build.mjs --install",
            origin: "agent",
            state: "exited",
            exit_code: 0,
            started_at: now - 42 * s,
            ended_at: now - 6 * s,
            lock_state: "done",
            queue_position: 0,
            host_id: "local",
            slot: 1,
            lock_timeout_sec: 300
          }
        ]
      };
    }

    if (key === "timeout-fetch") {
      var hist = buildBaseHistory(now, false);
      // Put a fresh prominent exit 124 bar at the front (finished 4m ago on w5090 Slot 1)
      var timeoutEnd = now - 4 * m;
      var timeoutDur = 10 * m;
      hist.unshift({
        attempt_id: "att-124-featured",
        host_id: "w5090",
        slot: 1,
        outcome: "timeout_124",
        exit_code: 124,
        signal: "SIGKILL",
        short_label: "playwright e2e (exit 124)",
        command: "npx playwright test tests/wsdashboard-memory.spec.ts --project=chromium",
        cwd: "agents-plugin-tool/frontend",
        started_at: timeoutEnd - timeoutDur,
        finished_at: timeoutEnd,
        duration_ms: timeoutDur,
        timeout_sec: 600,
        seen_at: timeoutEnd,
        sync_dirs: ["agents-plugin-tool/frontend", "agents-plugin-tool/internal/wsdashboard"],
        fetch_paths: [
          "agents-plugin-tool/frontend/test-results/last-report.json",
          "agents-plugin-tool/frontend/test-results/memory-spec-trace.zip",
          "agents-plugin-tool/frontend/test-results/chromium-stderr.log"
        ],
        reason: "상한 시간(10:00) 초과로 SIGKILL 강제 종료(exit 124) — 실패·타임아웃에서도 fetch_paths 3건이 보장 회수되었습니다."
      });

      return {
        rev: 63,
        scenario: key,
        talert: null,
        autoSelectId: "att-124-featured",
        hosts: makeHosts(["local", "w5090"]),
        active: [
          {
            attempt_id: "att-tf-loc1",
            host_id: "local",
            slot: 1,
            state: "running",
            short_label: "go vet",
            command: "go vet ./internal/wsdashboard/... && node frontend/build.mjs",
            cwd: "agents-plugin-tool",
            session_address: "devenv/develop/go-vet(subagent)",
            pid: 41208,
            liveness: "alive",
            started_at: now - (3 * m + 12 * s),
            seen_at: now - 3 * s,
            timeout_sec: 600,
            heartbeat_age_sec: 3,
            sync_dirs: [],
            fetch_paths: []
          },
          {
            attempt_id: "att-tf-w2",
            host_id: "w5090",
            slot: 2,
            state: "fetching",
            short_label: "go test -race",
            command: "go test -race ./internal/execjob/... ./internal/wslock/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/tier-router/w5090-race(subagent)",
            pid: 19844,
            liveness: "alive",
            started_at: now - (7 * m + 45 * s),
            seen_at: now - 2 * s,
            timeout_sec: 900,
            heartbeat_age_sec: 2,
            sync_dirs: ["agents-plugin-tool/internal/execjob"],
            fetch_paths: ["agents-plugin-tool/test-results/execjob-junit.xml"]
          }
        ],
        queued: [
          {
            attempt_id: "att-tf-q1",
            host_id: "w5090",
            queue_position: 1,
            short_label: "re-run playwright",
            command: "npx playwright test tests/wsdashboard-memory.spec.ts --retries=1",
            cwd: "agents-plugin-tool/frontend",
            session_address: "devenv/impl/wb-load-more/wsdashboard(subagent)",
            requester: "subagent (wsdashboard)",
            external: false,
            pid: null,
            enqueued_at: now - 48 * s,
            seen_at: now - 2 * s,
            timeout_sec: 900,
            eta_sec: 140,
            sync_dirs: ["agents-plugin-tool/frontend"],
            fetch_paths: ["agents-plugin-tool/frontend/test-results/last-report.json"]
          }
        ],
        history: hist,
        execJobs: [
          {
            id: "job-tf-1",
            attempt_id: "att-tf-loc1",
            command: "go vet ./internal/wsdashboard/...",
            origin: "agent",
            state: "running",
            started_at: now - (3 * m + 12 * s),
            lock_state: "running",
            queue_position: 0,
            host_id: "local",
            slot: 1,
            lock_timeout_sec: 600
          }
        ]
      };
    }

    if (key === "multi-host") {
      var mh = 3600 * 1000;
      return {
        rev: 77,
        scenario: key,
        talert: null,
        autoSelectId: "att-mh-w1",
        hosts: makeHosts(["local", "w5090", "mac-m4", "linux-ci"]),
        active: [
          {
            attempt_id: "att-mh-loc1",
            host_id: "local",
            slot: 1,
            state: "running",
            short_label: "playwright",
            command: "npm run test:e2e -- --project=chromium",
            cwd: "agents-plugin-tool/frontend",
            session_address: "devenv/impl/sky-hires/playwright",
            pid: 51204,
            liveness: "alive",
            started_at: now - (21 * m + 18 * s),
            seen_at: now - 4 * s,
            timeout_sec: 1800,
            heartbeat_age_sec: 4,
            sync_dirs: [],
            fetch_paths: ["agents-plugin-tool/frontend/test-results/last-report.json"]
          },
          {
            attempt_id: "att-mh-loc2",
            host_id: "local",
            slot: 2,
            state: "running",
            short_label: "go vet",
            command: "go vet ./internal/wsdashboard/... ./internal/wswhiteboard/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/develop/go-vet(subagent)",
            pid: 51920,
            liveness: "alive",
            started_at: now - 35 * s,
            seen_at: now - 2 * s,
            timeout_sec: 600,
            heartbeat_age_sec: 2,
            sync_dirs: [],
            fetch_paths: []
          },
          {
            attempt_id: "att-mh-w1",
            host_id: "w5090",
            slot: 1,
            state: "running",
            short_label: "go test wsdashboard",
            command: "go test -race ./internal/wsdashboard/... ./internal/execjob/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/wb-load-more/wsdashboard(subagent)",
            pid: 19402,
            liveness: "alive",
            started_at: now - (98 * m + 25 * s),
            seen_at: now - 3 * s,
            timeout_sec: 7200,
            heartbeat_age_sec: 3,
            sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
            fetch_paths: ["agents-plugin-tool/test-results/wsdashboard-junit.xml"]
          },
          {
            attempt_id: "att-mh-w2",
            host_id: "w5090",
            slot: 2,
            state: "syncing",
            short_label: "w5090-race",
            command: "go test -race ./internal/mcp/... ./internal/wslock/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/tier-router/w5090-race(subagent)",
            pid: 20118,
            liveness: "alive",
            started_at: now - (4 * m + 10 * s),
            seen_at: now - 5 * s,
            timeout_sec: 600,
            heartbeat_age_sec: 5,
            sync_dirs: ["agents-plugin-tool/internal/mcp"],
            fetch_paths: ["agents-plugin-tool/test-results/mcp-junit.xml"]
          },
          {
            attempt_id: "att-mh-w3",
            host_id: "w5090",
            slot: 3,
            state: "suspect",
            short_label: "sky-hires tiling",
            command: "go test -v ./internal/wswhiteboard -run TestSkyHiresTiling",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/sky-hires/tiling-bench",
            pid: 21490,
            liveness: "stale",
            started_at: now - (11 * m + 5 * s),
            seen_at: now - 52 * s,
            timeout_sec: 720,
            heartbeat_age_sec: 52,
            sync_dirs: ["agents-plugin-tool/internal/wswhiteboard"],
            fetch_paths: ["agents-plugin-tool/test-results/sky-hires.log"]
          },
          {
            attempt_id: "att-mh-mac1",
            host_id: "mac-m4",
            slot: 1,
            state: "running",
            short_label: "darwin bundle",
            command: "GOOS=darwin GOARCH=arm64 go test ./internal/launcher/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/develop/darwin-launcher(subagent)",
            pid: 8831,
            liveness: "alive",
            started_at: now - (5 * m + 15 * s),
            seen_at: now - 6 * s,
            timeout_sec: 600,
            heartbeat_age_sec: 6,
            sync_dirs: ["agents-plugin-tool/internal/launcher"],
            fetch_paths: []
          },
          {
            attempt_id: "att-mh-lin1",
            host_id: "linux-ci",
            slot: 1,
            state: "running",
            short_label: "linux race",
            command: "go test -race ./internal/wsflow/... ./internal/daemon/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/contract-audit/linux-race(subagent)",
            pid: 31044,
            liveness: "alive",
            started_at: now - (7 * m + 2 * s),
            seen_at: now - 4 * s,
            timeout_sec: 900,
            heartbeat_age_sec: 4,
            sync_dirs: ["agents-plugin-tool/internal/wsflow"],
            fetch_paths: ["agents-plugin-tool/test-results/linux-race.xml"]
          },
          {
            attempt_id: "att-mh-lin2",
            host_id: "linux-ci",
            slot: 2,
            state: "running",
            short_label: "vite build",
            command: "npm run build && npm run test:unit",
            cwd: "agents-plugin-tool/frontend",
            session_address: "devenv/impl/pinned-gallery/frontend-ci",
            pid: 31809,
            liveness: "alive",
            started_at: now - (3 * m + 48 * s),
            seen_at: now - 3 * s,
            timeout_sec: 600,
            heartbeat_age_sec: 3,
            sync_dirs: ["agents-plugin-tool/frontend"],
            fetch_paths: []
          }
        ],
        queued: [
          {
            attempt_id: "att-mh-q1",
            host_id: "local",
            queue_position: 1,
            short_label: "token lint",
            command: "node scripts/check-tokens.mjs --strict",
            cwd: "agents-plugin-tool",
            session_address: "devenv/develop/css-tokens(subagent)",
            requester: "subagent (css-tokens)",
            external: false,
            pid: null,
            enqueued_at: now - (2 * m + 54 * s),
            seen_at: now - 2 * s,
            timeout_sec: 300,
            eta_sec: 120,
            sync_dirs: [],
            fetch_paths: []
          },
          {
            attempt_id: "att-mh-q2",
            host_id: "w5090",
            queue_position: 1,
            short_label: "w5090 integration",
            command: "go test -race ./internal/wsdashboard -run TestLockTimeline",
            cwd: "agents-plugin-tool",
            session_address: "devenv/impl/exec-lock-v2/timeline-e2e(subagent)",
            requester: "subagent (timeline-e2e)",
            external: false,
            pid: null,
            enqueued_at: now - (1 * mh + 12 * m + 8 * s),
            seen_at: now - 4 * s,
            timeout_sec: 600,
            eta_sec: 180,
            sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
            fetch_paths: ["agents-plugin-tool/test-results/timeline-junit.xml"]
          },
          {
            attempt_id: "att-mh-q3",
            host_id: "w5090",
            queue_position: 2,
            short_label: "wsi18n verify",
            command: "go test ./internal/wsi18n/...",
            cwd: "agents-plugin-tool",
            session_address: "devenv/develop/i18n-sync",
            requester: "lead (devenv/develop)",
            external: false,
            pid: null,
            enqueued_at: now - (9 * m + 31 * s),
            seen_at: now - 2 * s,
            timeout_sec: 300,
            eta_sec: 240,
            sync_dirs: ["agents-plugin-tool/internal/wsi18n"],
            fetch_paths: []
          },
          {
            attempt_id: "att-mh-q4",
            host_id: "linux-ci",
            queue_position: 1,
            short_label: "package tar",
            command: "bash scripts/package-plugin.sh --verify",
            cwd: ".",
            session_address: "devenv/develop/release-dryrun(subagent)",
            requester: "subagent (release-dryrun)",
            external: false,
            pid: null,
            enqueued_at: now - 40 * s,
            seen_at: now - 5 * s,
            timeout_sec: 600,
            eta_sec: 150,
            sync_dirs: [],
            fetch_paths: ["dist/package-verify.log"]
          }
        ],
        history: buildBaseHistory(now, true),
        execJobs: [
          {
            id: "job-mh-1",
            attempt_id: "att-mh-w1",
            command: "go test -race ./internal/wsdashboard/...",
            origin: "agent",
            state: "running",
            started_at: now - (8 * m + 25 * s),
            lock_state: "running",
            queue_position: 0,
            host_id: "w5090",
            slot: 1,
            lock_timeout_sec: 900
          },
          {
            id: "job-mh-q",
            attempt_id: "att-mh-q2",
            command: "go test -race ./internal/wsdashboard -run TestLockTimeline",
            origin: "agent",
            state: "running",
            started_at: now - (1 * mh + 12 * m + 8 * s),
            lock_state: "queued",
            queue_position: 1,
            host_id: "w5090",
            lock_timeout_sec: 600
          }
        ]
      };
    }

    // Scenarios 1 ("default") and 5 ("mobile") share the canonical 2-host 6-slot dataset (5/6 active, +5 queued)
    // Showcases 3 distinct running durations: ~38s (just-started), ~22m (medium), ~1h 46m (long-running)
    // Queue longest waits: w5090 3:44:25 (3 queued), Local PC 0:04:18 (2 queued)
    var isMobile = key === "mobile";
    var h = 3600 * 1000;
    return {
      rev: 42,
      scenario: key,
      talert: isMobile ? "w5090 대기열 혼잡 (+3 대기)" : null,
      autoSelectId: "att-def-loc2",
      hosts: makeHosts(["local", "w5090"]),
      active: [
        {
          attempt_id: "att-def-loc1",
          host_id: "local",
          slot: 1,
          state: "running",
          short_label: "playwright e2e",
          command: "npm run test:e2e -- --project=chromium",
          cwd: "agents-plugin-tool/frontend",
          session_address: "devenv/impl/sky-hires/playwright",
          pid: 48210,
          liveness: "alive",
          started_at: now - (22 * m + 15 * s),
          seen_at: now - 3 * s,
          timeout_sec: 1800,
          heartbeat_age_sec: 3,
          sync_dirs: [],
          fetch_paths: ["agents-plugin-tool/frontend/test-results/last-report.json"]
        },
        {
          attempt_id: "att-def-loc2",
          host_id: "local",
          slot: 2,
          state: "running",
          short_label: "go vet",
          command: "go vet ./internal/wsdashboard/... && node frontend/build.mjs",
          cwd: "agents-plugin-tool",
          session_address: "devenv/develop/go-vet(subagent)",
          pid: 49104,
          liveness: "alive",
          started_at: now - 38 * s,
          seen_at: now - 2 * s,
          timeout_sec: 600,
          heartbeat_age_sec: 2,
          sync_dirs: [],
          fetch_paths: []
        },
        {
          attempt_id: "att-def-w1",
          host_id: "w5090",
          slot: 1,
          state: "running",
          short_label: "go test wsdashboard",
          command: "go test -race ./internal/wsdashboard/... ./internal/execjob/...",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/wb-load-more/wsdashboard(subagent)",
          pid: 19402,
          liveness: "alive",
          started_at: now - (106 * m + 12 * s),
          seen_at: now - 4 * s,
          timeout_sec: 7200,
          heartbeat_age_sec: 4,
          sync_dirs: ["agents-plugin-tool/internal/wsdashboard", "agents-plugin-tool/internal/execjob"],
          fetch_paths: ["agents-plugin-tool/test-results/wsdashboard-junit.xml"]
        },
        {
          attempt_id: "att-def-w2",
          host_id: "w5090",
          slot: 2,
          state: "syncing",
          short_label: "w5090-race",
          command: "go test -race ./internal/mcp/... ./internal/wslock/...",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/tier-router/w5090-race(subagent)",
          pid: 20118,
          liveness: "alive",
          started_at: now - (18 * m + 40 * s),
          seen_at: now - 6 * s,
          timeout_sec: 1800,
          heartbeat_age_sec: 6,
          sync_dirs: ["agents-plugin-tool/internal/mcp", "agents-plugin-tool/internal/wslock"],
          fetch_paths: ["agents-plugin-tool/test-results/mcp-race-junit.xml"]
        },
        {
          attempt_id: "att-def-w3",
          host_id: "w5090",
          slot: 3,
          state: "suspect",
          short_label: "gallery cursor",
          command: "go test -v ./internal/wswhiteboard -run TestPinnedGallery",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/pinned-gallery/cursor-state",
          pid: 21490,
          liveness: "stale",
          started_at: now - (42 * m + 10 * s),
          seen_at: now - 48 * s,
          timeout_sec: 3600,
          heartbeat_age_sec: 48,
          sync_dirs: ["agents-plugin-tool/internal/wswhiteboard"],
          fetch_paths: ["agents-plugin-tool/test-results/gallery-trace.zip"]
        }
      ],
      queued: [
        {
          attempt_id: "att-def-q1",
          host_id: "local",
          queue_position: 1,
          short_label: "eslint strict",
          command: "npm run lint -- --max-warnings=0",
          cwd: "agents-plugin-tool/frontend",
          session_address: "devenv/develop/frontend-lint(subagent)",
          requester: "subagent (frontend-lint)",
          external: false,
          pid: null,
          enqueued_at: now - (4 * m + 18 * s),
          seen_at: now - 3 * s,
          timeout_sec: 300,
          eta_sec: 90,
          sync_dirs: [],
          fetch_paths: ["agents-plugin-tool/frontend/lint-report.json"]
        },
        {
          attempt_id: "att-def-q4",
          host_id: "local",
          queue_position: 2,
          short_label: "frontend typecheck",
          command: "npx tsc --noEmit -p frontend/tsconfig.json",
          cwd: "agents-plugin-tool/frontend",
          session_address: "devenv/impl/mockup-v4/typecheck",
          requester: "lead (devenv/impl/mockup-v4)",
          external: false,
          pid: null,
          enqueued_at: now - (1 * m + 12 * s),
          seen_at: now - 2 * s,
          timeout_sec: 300,
          eta_sec: 165,
          sync_dirs: [],
          fetch_paths: []
        },
        {
          attempt_id: "att-def-q2",
          host_id: "w5090",
          queue_position: 1,
          short_label: "timeline e2e suite",
          command: "go test -race ./internal/wsdashboard -run TestLockTimeline",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/exec-lock-v4/timeline-e2e(subagent)",
          requester: "subagent (timeline-e2e)",
          external: false,
          pid: null,
          enqueued_at: now - (3 * h + 44 * m + 25 * s),
          seen_at: now - 4 * s,
          timeout_sec: 600,
          eta_sec: 180,
          sync_dirs: ["agents-plugin-tool/internal/wsdashboard"],
          fetch_paths: ["agents-plugin-tool/test-results/timeline-junit.xml"]
        },
        {
          attempt_id: "att-def-q3",
          host_id: "w5090",
          queue_position: 2,
          short_label: "mcp hello compat",
          command: "go test ./internal/mcp -run TestHelloCompat",
          cwd: "agents-plugin-tool",
          session_address: "devenv/develop/mcp-smoke",
          requester: "lead (devenv/develop)",
          external: false,
          pid: null,
          enqueued_at: now - (18 * m + 42 * s),
          seen_at: now - 2 * s,
          timeout_sec: 600,
          eta_sec: 270,
          sync_dirs: ["agents-plugin-tool/internal/mcp"],
          fetch_paths: []
        },
        {
          attempt_id: "att-def-q5",
          host_id: "w5090",
          queue_position: 3,
          short_label: "execjob cancel test",
          command: "go test -race ./internal/execjob -run TestCancelDequeue",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/queue-ops/cancel-test(subagent)",
          requester: "subagent (cancel-test)",
          external: false,
          pid: null,
          enqueued_at: now - (2 * m + 15 * s),
          seen_at: now - 1 * s,
          timeout_sec: 600,
          eta_sec: 340,
          sync_dirs: ["agents-plugin-tool/internal/execjob"],
          fetch_paths: ["agents-plugin-tool/test-results/execjob-cancel.xml"]
        }
      ],
      history: buildBaseHistory(now, false),
      execJobs: [
        {
          id: "job-def-loc1",
          attempt_id: "att-def-loc1",
          command: "npm run test:e2e -- --project=chromium",
          origin: "agent",
          state: "running",
          started_at: now - (22 * m + 15 * s),
          lock_state: "running",
          queue_position: 0,
          host_id: "local",
          slot: 1,
          lock_timeout_sec: 1800
        },
        {
          id: "job-def-q2",
          attempt_id: "att-def-q2",
          command: "go test -race ./internal/wsdashboard -run TestLockTimeline",
          origin: "agent",
          state: "running",
          started_at: now - (3 * h + 44 * m + 25 * s),
          lock_state: "queued",
          queue_position: 1,
          host_id: "w5090",
          lock_timeout_sec: 600
        },
        {
          id: "job-def-done",
          command: "node frontend/build.mjs --install",
          origin: "user",
          state: "exited",
          exit_code: 0,
          started_at: now - (4 * m + 15 * s),
          ended_at: now - 18 * s,
          lock_state: "done",
          queue_position: 0,
          host_id: "local",
          slot: 1,
          lock_timeout_sec: 300
        }
      ]
    };
  }

  function createMockApi() {
    var store = createFixtures("default");
    var listeners = [];

    function totalCapacity() {
      return store.hosts.reduce(function (sum, h) { return sum + (h.capacity || 0); }, 0);
    }

    function computeSummary() {
      var activeCount = store.active.length;
      var cap = totalCapacity();
      var queuedCount = store.queued.length;
      var hasSuspect = store.active.some(function (a) { return a.state === "suspect"; });
      var hasFencing = store.active.some(function (a) { return a.state === "fencing"; });
      return {
        rev: store.rev,
        active: activeCount,
        capacity: cap,
        queued: queuedCount,
        has_suspect: hasSuspect,
        has_fencing: hasFencing,
        has_talert: !!store.talert
      };
    }

    function emit(kind, extra) {
      store.rev += 1;
      var summary = computeSummary();
      listeners.forEach(function (fn) {
        try {
          fn({ type: kind, summary: summary, extra: extra || null });
        } catch (err) {
          // Ignore subscriber errors in mock bus
        }
      });
    }

    function renumberHostQueue(hostId) {
      var pos = 1;
      store.queued.forEach(function (q) {
        if (q.host_id === hostId) {
          q.queue_position = pos++;
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === q.attempt_id) {
              j.queue_position = q.queue_position;
            }
          });
        }
      });
    }

    function promoteNextForHost(hostId, freedSlot) {
      var bestIdx = -1;
      store.queued.forEach(function (q, i) {
        if (q.host_id !== hostId) return;
        if (bestIdx < 0 || q.queue_position < store.queued[bestIdx].queue_position ||
          (q.queue_position === store.queued[bestIdx].queue_position && q.enqueued_at < store.queued[bestIdx].enqueued_at)) {
          bestIdx = i;
        }
      });
      if (bestIdx < 0) return null;
      var next = store.queued.splice(bestIdx, 1)[0];
      var now = Date.now();
      var slotNum = freedSlot || 1;
      var activeItem = {
        attempt_id: next.attempt_id,
        host_id: hostId,
        slot: slotNum,
        state: hostId === "local" ? "running" : (next.sync_dirs && next.sync_dirs.length ? "syncing" : "running"),
        short_label: next.short_label,
        command: next.command,
        cwd: next.cwd,
        session_address: next.session_address,
        pid: next.pid || (hostId === "local" ? 52340 : 23190),
        liveness: "alive",
        started_at: now,
        seen_at: now,
        timeout_sec: next.timeout_sec || 600,
        heartbeat_age_sec: 1,
        sync_dirs: next.sync_dirs || [],
        fetch_paths: next.fetch_paths || []
      };
      store.active.push(activeItem);
      store.execJobs.forEach(function (j) {
        if (j.attempt_id === next.attempt_id) {
          j.lock_state = "running";
          j.queue_position = 0;
          j.slot = slotNum;
          j.started_at = now;
        }
      });
      renumberHostQueue(hostId);
      return activeItem;
    }

    function findFreeSlotForHost(hostId) {
      var host = store.hosts.find(function (h) { return h.id === hostId; });
      var cap = host ? host.capacity : 1;
      for (var sNum = 1; sNum <= cap; sNum++) {
        var used = store.active.some(function (a) { return a.host_id === hostId && a.slot === sNum; });
        if (!used) return sNum;
      }
      return 1;
    }

    return {
      subscribe: function (fn) {
        listeners.push(fn);
        return function () {
          listeners = listeners.filter(function (item) { return item !== fn; });
        };
      },

      loadScenario: function (name) {
        store = createFixtures(name || "default");
        var summary = computeSummary();
        listeners.forEach(function (fn) {
          fn({ type: "scenario", summary: summary, scenario: store.scenario });
        });
        return this.getTimeline();
      },

      getMeta: function () {
        return {
          scenario: store.scenario,
          talert: store.talert,
          rev: store.rev,
          autoSelectId: store.autoSelectId
        };
      },

      // Models GET /api/locks/timeline
      getTimeline: function () {
        return delay(45).then(function () {
          return deepClone({
            rev: store.rev,
            summary: computeSummary(),
            hosts: store.hosts,
            active: store.active,
            queued: store.queued,
            history: store.history
          });
        });
      },

      // Models POST /api/locks/fence { attempt_id } triggered after WsHoldConfirm 1.5s hold
      fenceSlot: function (payload) {
        var req = payload || {};
        var idx = store.active.findIndex(function (a) { return a.attempt_id === req.attempt_id; });
        if (idx < 0) {
          return delay(80).then(function () {
            return { ok: false, error: "대상 실행 슬롯이 이미 해제되었습니다." };
          });
        }
        var target = store.active.splice(idx, 1)[0];
        var now = Date.now();
        var fencedEntry = {
          attempt_id: target.attempt_id,
          host_id: target.host_id,
          slot: target.slot,
          outcome: "fenced",
          exit_code: 137,
          signal: "SIGKILL",
          short_label: target.short_label,
          command: target.command,
          cwd: target.cwd,
          started_at: target.started_at,
          finished_at: now,
          duration_ms: Math.max(1500, now - target.started_at),
          timeout_sec: target.timeout_sec,
          seen_at: now,
          sync_dirs: target.sync_dirs || [],
          fetch_paths: target.fetch_paths || [],
          reason: "WsHoldConfirm(1.5s) 수동 강제 해제로 펜싱됨 (SIGKILL)"
        };
        store.history.unshift(fencedEntry);
        if (store.history.length > 150) store.history.length = 150;

        store.execJobs.forEach(function (j) {
          if (j.attempt_id === target.attempt_id) {
            j.state = "stopped";
            j.ended_at = now;
            j.lock_state = "fenced";
          }
        });

        var promoted = promoteNextForHost(target.host_id, target.slot);
        emit("locks", { fenced: fencedEntry.attempt_id, promoted: promoted ? promoted.attempt_id : null });
        return delay(70).then(function () {
          return {
            ok: true,
            fenced_attempt_id: fencedEntry.attempt_id,
            promoted: promoted ? deepClone(promoted) : null
          };
        });
      },

      // Models POST /api/locks/cancel { attempt_id }
      cancelWaiter: function (payload) {
        var req = payload || {};
        return delay(90).then(function () {
          var idx = store.queued.findIndex(function (q) { return q.attempt_id === req.attempt_id; });
          if (idx < 0) {
            return { ok: false, error: "대기열 항목을 찾을 수 없습니다." };
          }
          var waiter = store.queued.splice(idx, 1)[0];
          var now = Date.now();
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === waiter.attempt_id) {
              j.state = "stopped";
              j.ended_at = now;
              j.lock_state = "canceled";
            }
          });
          renumberHostQueue(waiter.host_id);
          emit("execjobs", { canceled: waiter.attempt_id });
          return { ok: true, canceled_attempt_id: waiter.attempt_id };
        });
      },

      // Clears completed history bars while keeping active & queued intact
      clearHistory: function () {
        return delay(70).then(function () {
          store.history = [];
          emit("locks", { cleared_history: true });
          return { ok: true };
        });
      },

      getExecJobs: function () {
        return delay(30).then(function () {
          return deepClone({
            rev: store.rev,
            jobs: store.execJobs
          });
        });
      },

      // Simulates an SSE tick: advances syncing -> running -> completed -> promotes queued waiter
      simulateStep: function () {
        var now = Date.now();
        var syncing = store.active.find(function (a) { return a.state === "syncing"; });
        if (syncing) {
          syncing.state = "running";
          syncing.seen_at = now;
          syncing.heartbeat_age_sec = 1;
          emit("locks");
          return Promise.resolve(syncing.host_id + " Slot " + syncing.slot + " 동기화 완료 → 실행 중");
        }
        if (store.active.length > 0) {
          var done = store.active.shift();
          store.history.unshift({
            attempt_id: done.attempt_id,
            host_id: done.host_id,
            slot: done.slot,
            outcome: "pass",
            exit_code: 0,
            signal: null,
            short_label: done.short_label,
            command: done.command,
            cwd: done.cwd,
            started_at: done.started_at,
            finished_at: now,
            duration_ms: Math.max(2000, now - done.started_at),
            timeout_sec: done.timeout_sec,
            seen_at: now,
            sync_dirs: done.sync_dirs || [],
            fetch_paths: done.fetch_paths || [],
            reason: done.fetch_paths && done.fetch_paths.length
              ? "정상 완료 (exit 0) · fetch_paths " + done.fetch_paths.length + "건 회수"
              : "정상 종료 (exit 0)"
          });
          store.execJobs.forEach(function (j) {
            if (j.attempt_id === done.attempt_id) {
              j.state = "exited";
              j.exit_code = 0;
              j.ended_at = now;
              j.lock_state = "done";
            }
          });
          var promoted = promoteNextForHost(done.host_id, done.slot);
          emit("execjobs");
          return Promise.resolve(
            promoted
              ? done.host_id + " Slot " + done.slot + " 완료 → 대기 #1 승격 (" + promoted.session_address + ")"
              : done.host_id + " Slot " + done.slot + " 정상 완료 (exit 0)"
          );
        }
        // If completely idle, start a fresh simulated slot run so reviewer can keep testing
        var host = store.hosts[store.hosts.length > 1 ? 1 : 0];
        var freeSlot = findFreeSlotForHost(host.id);
        var simId = "att-sim-" + String(now).slice(-5);
        store.active.push({
          attempt_id: simId,
          host_id: host.id,
          slot: freeSlot,
          state: "running",
          short_label: "go test wslock",
          command: "go test -race ./internal/wslock/... ./internal/execjob/...",
          cwd: "agents-plugin-tool",
          session_address: "devenv/impl/wb-load-more/wsdashboard(subagent)",
          pid: 24910,
          liveness: "alive",
          started_at: now - 15 * s,
          seen_at: now - 1 * s,
          timeout_sec: 600,
          heartbeat_age_sec: 1,
          sync_dirs: host.id === "local" ? [] : ["agents-plugin-tool/internal/wslock"],
          fetch_paths: ["agents-plugin-tool/test-results/wslock-junit.xml"]
        });
        emit("locks");
        return Promise.resolve(host.name + " Slot " + freeSlot + " 새 작업 시작됨");
      }
    };
  }

  global.MockLockTimelineApi = createMockApi();
})(window);
