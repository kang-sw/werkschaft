/* mock-api.js — fixture adapter that mirrors the real dashboard lock endpoints:
     GET  /api/locks            -> { summary, hosts[], active[], queued[], history[], can_fence }
     GET  /api/locks/metrics    -> { local, hosts{} }   (404 => telemetry unavailable, "T0")
     POST /api/locks/fence      -> 204 | { code, message }
     POST /api/locks/cancel     -> 204 | { code, message }
   The UI (app.js) only talks to window.MockLocksApi; it never reads fixture
   arrays directly, so porting swaps this file for fetch() calls. Every method
   returns a Promise and takes a small simulated latency. */
(function (global) {
  "use strict";
  var MIN = 60000, T0 = Date.now(), LAT = 80;
  function at(minAgo) { return T0 - Math.round(minAgo * MIN); }
  function clone(x) { return JSON.parse(JSON.stringify(x)); }
  function later(fn, ms) {
    return new Promise(function (res, rej) {
      setTimeout(function () { try { res(fn()); } catch (e) { rej(e); } }, ms == null ? LAT : ms);
    });
  }

  var WT = "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\";
  function seed() {
    return {
      hosts: [
        { id: "local", name: "로컬 PC", domain: "local", status: "connected", slots: [
          { key: "default#1", lane: "default", slot_index: 1, capacity: 2 },
          { key: "default#2", lane: "default", slot_index: 2, capacity: 2 }] },
        { id: "w5090", name: "w5090", domain: "remote", status: "online", slots: [
          { key: "parallel#1", lane: "parallel", slot_index: 1, capacity: 3 },
          { key: "parallel#2", lane: "parallel", slot_index: 2, capacity: 3 },
          { key: "parallel#3", lane: "parallel", slot_index: 3, capacity: 3 }] }
      ],
      active: [
        { attempt_id: "a-local-1", host_id: "local", slot: "default#1", lane: "default", slot_index: 1, capacity: 2, state: "running",
          command: "go test ./internal/wsdashboard/... -run TestLocks -count=1 -timeout 10m",
          cwd: WT + "chowder-pectin-wince\\agents-plugin-tool", started_at: at(7.5), timeout_sec: 900, pid: 18420, can_fence: true, exclusive: true,
          session_address: "id:excavate-depose-rarity", priority: "user",
          session_path: { root_dir: "devenv", branch: "impl/develop/locks-detail", lead_label: "락 상세 패널 워커", subagents: ["코드 리뷰어"] },
          tele: { cpu: 42, mem: "2.1G", io: "12M/s", procs: 6 } },
        { attempt_id: "a-remote-1", host_id: "w5090", slot: "parallel#1", lane: "parallel", slot_index: 1, capacity: 3, state: "running",
          command: "bash -c \"export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsmcp/... ./internal/wslockremote/... -race -count=1 -run 'Test(Sftp|Hold|Fence)' -timeout 20m\"",
          cwd: "/home/kang/ws-build/devenv/agents-plugin-tool", started_at: at(3.2), timeout_sec: 1200, pid: 40117, can_fence: true,
          session_address: "id:forge-lantern-moss",
          session_path: { root_dir: "devenv", branch: "impl/develop/wave2c-sftp", lead_label: "sftp 해시 스킵 워커", subagents: [] },
          sync: { files_uploaded: 12, bytes_uploaded: 1887436, files_skipped: 2104, duration_ms: 1300 },
          tele: { cpu: 67, mem: "5.8G", io: "31M/s", procs: 14 } },
        { attempt_id: "a-remote-2", host_id: "w5090", slot: "parallel#2", lane: "parallel", slot_index: 2, capacity: 3, state: "syncing",
          command: "npm exec --package=node@24 -- node --test frontend/test/",
          cwd: "/home/kang/ws-build/devenv/agents-plugin-tool/frontend", started_at: at(1.1), timeout_sec: 600, pid: 40302, can_fence: true,
          session_address: "id:amber-fennel-quill",
          session_path: { root_dir: "devenv", branch: "impl/develop/fe-lock-capsule", lead_label: "푸터 캡슐 워커", subagents: ["탐색 에이전트", "리뷰어"] },
          sync: { files_uploaded: 3, bytes_uploaded: 98304, files_skipped: 2316, duration_ms: 700 },
          tele: { cpu: 18, mem: "1.2G", io: "4.0M/s", procs: 4 } }
      ],
      queued: [
        { attempt_id: "q-1", host_id: "w5090", lane: "parallel", queue_position: 1, enqueued_at: at(2.4), cancelable: true,
          command: "go test ./internal/wsmcp/... -race -count=1", cwd: "/home/kang/ws-build/devenv/agents-plugin-tool",
          owner: "워커 · fervent-lapis", timeout_sec: 1800, eta: "약 3분 후 시작", priority: "user",
          session_path: { root_dir: "devenv", branch: "impl/develop/mcp-race", lead_label: "mcp race 검증 워커", subagents: [] } },
        { attempt_id: "q-2", host_id: "w5090", lane: "parallel", queue_position: 2, enqueued_at: at(0.9), cancelable: false, external: true,
          command: "bash D:/sys_lock.sh remote go build ./...", cwd: "/home/kang/ws-build/devenv",
          owner: "외부 보유자", timeout_sec: 1200, eta: "약 6분 후 시작", session_path: null }
      ],
      history: [
        { attempt_id: "h-pass-1", host_id: "local", slot: "default#2", lane: "default", slot_index: 2, capacity: 2, outcome: "pass",
          command: "pnpm --filter dashboard build", cwd: WT + "chowder-pectin-wince\\agents-plugin-tool\\frontend",
          started_at: at(36), finished_at: at(36) + 402000, duration_ms: 402000, exit_code: 0, timeout_sec: 600,
          session_path: { root_dir: "devenv", branch: "impl/develop/locks-detail", lead_label: "락 상세 패널 워커", subagents: [] } },
        { attempt_id: "h-pass-2", host_id: "local", slot: "default#1", lane: "default", slot_index: 1, capacity: 2, outcome: "pass",
          command: "go build ./... && go vet ./...", cwd: WT + "chowder-pectin-wince\\agents-plugin-tool",
          started_at: at(40), finished_at: at(40) + 204000, duration_ms: 204000, exit_code: 0, timeout_sec: 300,
          session_path: { root_dir: "devenv", branch: "impl/develop/locks-detail", lead_label: "락 상세 패널 워커", subagents: [] } },
        { attempt_id: "h-fail-1", host_id: "w5090", slot: "parallel#3", lane: "parallel", slot_index: 3, capacity: 3, outcome: "fail",
          command: "go test ./internal/wsdashboard/... -race -count=1", cwd: "/home/kang/ws-build/devenv/agents-plugin-tool",
          started_at: at(41), finished_at: at(41) + 664000, duration_ms: 664000, exit_code: 1, timeout_sec: 1200,
          notice: "FAIL github.com/werkschaft/devenv/internal/wsdashboard 3.412s — TestLocksTrigger/split_counts",
          fetch_paths: [".runtime/test-report.xml", ".runtime/race.log"], fetch_status: { state: "kept", missing: [], error: "" },
          sync: { files_uploaded: 214, bytes_uploaded: 40079360, files_skipped: 1902, duration_ms: 4100 },
          session_path: { root_dir: "devenv", branch: "impl/develop/fe-lock-capsule", lead_label: "푸터 캡슐 워커", subagents: ["리뷰어"] } },
        { attempt_id: "h-timeout-1", host_id: "w5090", slot: "parallel#1", lane: "parallel", slot_index: 1, capacity: 3, outcome: "timeout",
          command: "npm run e2e -- --project=chromium", cwd: "/home/kang/ws-build/devenv/agents-plugin-tool/frontend",
          started_at: at(43), finished_at: at(43) + 1200000, duration_ms: 1200000, exit_code: 124, timeout_sec: 1200,
          sync: { files_uploaded: 0, bytes_uploaded: 0, files_skipped: 2319, duration_ms: 600 },
          session_path: { root_dir: "devenv", branch: "impl/develop/e2e-flake", lead_label: "e2e 안정화 워커", subagents: [] } },
        { attempt_id: "h-fenced-1", host_id: "local", slot: "default#2", lane: "default", slot_index: 2, capacity: 2, outcome: "fenced",
          command: "go test ./... -count=1", cwd: WT + "chowder-pectin-wince\\agents-plugin-tool",
          started_at: at(26), finished_at: at(26) + 410000, duration_ms: 410000, exit_code: null, signal: "SIGKILL", timeout_sec: 900,
          session_path: { root_dir: "devenv", branch: "impl/develop/locks-detail", lead_label: "락 상세 패널 워커", subagents: [] } }
      ]
    };
  }
  var S = seed();

  function summary() {
    var remote = S.active.filter(function (a) { return a.host_id !== "local"; }).length;
    return { active: S.active.length, remote_active: remote, queued: S.queued.length,
      has_suspect: false, has_fencing: false };
  }
  function viewOut() {
    return { summary: summary(), hosts: S.hosts, active: S.active, queued: S.queued, history: S.history, can_fence: true };
  }
  function find(list, id) {
    for (var i = 0; i < list.length; i++) if (list[i].attempt_id === id) return i;
    return -1;
  }

  /* ---- footer capsule scenario fixtures (summary + local metrics only) ---- */
  var GIB = 1073741824;
  /* cpu in percent, memory as used GiB of a 64 GiB machine (mem_pct is derived like the real payload). */
  function mHost(cpu, usedGiB) {
    var total = 64 * GIB, used = Math.round(usedGiB * GIB);
    return { status: "ok", cpu_pct: cpu, mem_pct: used / total * 100, mem_total_bytes: total, mem_used_bytes: used, sampled_at: new Date().toISOString() };
  }
  function sum(a, r, q, suspect) { return { active: a, remote_active: r, queued: q, has_suspect: !!suspect, has_fencing: false }; }
  var CAPSULE = [
    { id: "idle", label: "유휴", sub: "0 / 0", summary: sum(0, 0, 0), queued: [], metrics: { local: mHost(9, 3.4) } },
    { id: "local", label: "로컬만 실행 중", sub: "로컬 2 · 원격 0", summary: sum(2, 0, 0), queued: [], metrics: { local: mHost(55, 21.6) } },
    { id: "remote", label: "원격만 실행 중", sub: "로컬 0 · 원격 3", summary: sum(3, 3, 0), queued: [], metrics: { local: mHost(6, 9.8) } },
    { id: "mixed", label: "로컬 + 원격 실행 중", sub: "로컬 1 · 원격 2", summary: sum(3, 2, 0), queued: [], metrics: { local: mHost(42, 18.2) } },
    { id: "warn", label: "경고 / 고부하", sub: "로컬 2 + 대기 1 · 원격 1 + 대기 1", summary: sum(3, 1, 2, true), queued: [{ host_id: "local" }, { host_id: "w5090" }], metrics: { local: mHost(91, 52.7) } },
    { id: "t0", label: "텔레메트리 미연결 (T0)", sub: "CPU/메모리 없음", summary: sum(3, 2, 0), queued: [], metrics: null },
    { id: "narrow", label: "좁은 폭 / 모바일", sub: "메모리 → CPU 순으로 사라짐", summary: sum(3, 2, 0), queued: [], metrics: { local: mHost(42, 18.2) }, width: 380 }
  ];

  global.MockLocksApi = {
    now: T0,
    /* GET /api/locks */
    getLocks: function () { return later(function () { return clone(viewOut()); }); },
    /* GET /api/locks/metrics — per-host strip in the modal */
    getMetrics: function () {
      return later(function () {
        return { local: mHost(42, 18.2), hosts: { local: mHost(42, 18.2), w5090: mHost(67, 24.3) } };
      });
    },
    /* POST /api/locks/fence */
    fence: function (body) {
      return later(function () {
        var i = find(S.active, body && body.domain);
        if (i < 0) throw { code: "not_active", message: "이미 끝난 실행입니다" };
        var a = S.active.splice(i, 1)[0], now = Date.now();
        S.history.push(Object.assign({}, a, { outcome: "fenced", finished_at: now, duration_ms: now - a.started_at, exit_code: null, signal: "SIGKILL", state: undefined }));
        return { ok: true };
      }, 420);
    },
    /* POST /api/locks/cancel */
    cancel: function (body) {
      return later(function () {
        var i = find(S.queued, body && body.domain);
        if (i < 0) throw { code: "not_queued", message: "이미 대기열에 없습니다" };
        if (!S.queued[i].cancelable) throw { code: "not_cancelable", message: "이 대시보드가 띄운 대기만 취소할 수 있습니다" };
        S.queued.splice(i, 1);
        S.queued.forEach(function (q, n) { q.queue_position = n + 1; });
        return { ok: true };
      }, 300);
    },
    reset: function () { S = seed(); return later(function () { return clone(viewOut()); }, 0); },
    /* Footer capsule: the same two payloads the live pill reads. metrics === null models a 404 (T0). */
    capsuleScenarios: function () { return CAPSULE.map(function (s) { return { id: s.id, label: s.label, sub: s.sub, width: s.width || 0 }; }); },
    getCapsule: function (id) {
      return later(function () {
        var s = CAPSULE.filter(function (x) { return x.id === id; })[0] || CAPSULE[0];
        return clone({ view: { summary: s.summary, queued: s.queued }, metrics: s.metrics, width: s.width || 0 });
      }, 30);
    }
  };
})(window);
