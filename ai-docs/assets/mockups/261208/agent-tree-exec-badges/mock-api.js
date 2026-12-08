/* mock-api.js — fixture adapter for the agent-tree exec badge mockup.
   Mirrors the shape a real dashboard endpoint would return:
     MockApi.getAgentTree()  -> { ok, data: { lead, folded, roots[] }, meta: { serverNow } }
     MockApi.listExecJobs()  -> { ok, data: { jobs[] },               meta: { serverNow } }
   Rejects with { ok:false, error:{ code, message } } when failure is simulated.
   Job: { id, owner, kind: "shell"|"locked"|"ssh", state: "running"|"queued",
          cmd, cwd, startedAt(ms), lane, host, queuePos }
   owner is an agent id from the tree, or "lead" for the root lead session.
   Everything the UI needs to be clock-correct is derived from meta.serverNow. */
(function () {
  "use strict";
  var T0 = Date.now(), skew = 0, failing = false, listeners = [], seq = 100, LATENCY = 70;
  function now() { return Date.now() + skew; }
  function ago(sec) { return T0 - sec * 1000; }

  var tree = {
    lead: "lead",
    folded: 6,
    roots: [
      { id: "a1", label: "planner", harness: "claude", tierRank: "xlarge", state: "tool", children: [
        { id: "a2", label: "impl-1", harness: "codex", tierRank: "large", state: "holding", children: [] },
        { id: "a3", label: "impl-2", harness: "codex", tierRank: "medium", state: "thinking", children: [
          { id: "a7", label: "probe", harness: "codex", tierRank: "small", state: "tool", children: [] }
        ] }
      ] },
      { id: "a4", label: "reviewer", harness: "claude", tierRank: "large", state: "tool", children: [
        { id: "a5", label: "scan-a", harness: "agy", tierRank: "medium", state: "idle", children: [] },
        { id: "a6", label: "scan-b", harness: "agy", tierRank: "small", state: "idle", children: [] }
      ] },
      { id: "a8", label: "linter", harness: "codex", tierRank: "medium", state: "thinking", children: [] }
    ]
  };

  var jobs = [
    { id: "j1", owner: "lead", kind: "shell", state: "running", cmd: "go test ./internal/wsdashboard/... -run TestHud -count=1", cwd: "~/devenv/agents-plugin-tool", startedAt: ago(192), lane: "", host: "local" },
    { id: "j2", owner: "a1", kind: "shell", state: "running", cmd: "tail -f .ws/logs/daemon.log | rg --line-buffered WARN", cwd: "~/devenv", startedAt: ago(318), lane: "", host: "local" },
    { id: "j3", owner: "a1", kind: "ssh", state: "running", cmd: "python train.py --epochs 40 --bs 64 --amp", cwd: "/data/runs/exp-17", startedAt: ago(905), lane: "gpu0", host: "w5090" },
    { id: "j4", owner: "a1", kind: "ssh", state: "running", cmd: "cargo build --release -p wsd", cwd: "~/src/devenv", startedAt: ago(140), lane: "build", host: "ThinkPad" },
    { id: "j5", owner: "a2", kind: "locked", state: "queued", cmd: "go test ./... -race", cwd: "~/devenv", startedAt: ago(128), lane: "go-test", host: "local", queuePos: 2 },
    { id: "j6", owner: "a3", kind: "locked", state: "running", cmd: "make build-all", cwd: "~/devenv", startedAt: ago(241), lane: "build", host: "local" },
    { id: "j7", owner: "a3", kind: "shell", state: "running", cmd: "npm run build", cwd: "~/devenv/agents-plugin-tool/frontend", startedAt: ago(38), lane: "", host: "local" },
    { id: "j8", owner: "a8", kind: "locked", state: "running", cmd: "pnpm lint --max-warnings 0", cwd: "~/devenv/agents-plugin-tool/frontend", startedAt: ago(96), lane: "lint", host: "local" },
    { id: "j9", owner: "a8", kind: "locked", state: "queued", cmd: "pnpm typecheck", cwd: "~/devenv/agents-plugin-tool/frontend", startedAt: ago(88), lane: "lint", host: "local", queuePos: 1 },
    { id: "j10", owner: "a7", kind: "shell", state: "running", cmd: "rg -n \"TODO|FIXME\" internal/ | head -200", cwd: "~/devenv/agents-plugin-tool", startedAt: ago(75), lane: "", host: "local" },
    { id: "j11", owner: "a7", kind: "shell", state: "running", cmd: "sleep 900 && ws notify done", cwd: "~/devenv", startedAt: ago(160), lane: "", host: "local" },
    { id: "j12", owner: "a7", kind: "shell", state: "running", cmd: "watch -n5 ws status --brief", cwd: "~/devenv", startedAt: ago(410), lane: "", host: "local" }
  ];
  var seedCopy = JSON.parse(JSON.stringify(jobs));

  function clone(x) { return JSON.parse(JSON.stringify(x)); }
  function emit() { listeners.slice().forEach(function (fn) { fn(); }); }
  function reply(data) {
    return new Promise(function (resolve, reject) {
      setTimeout(function () {
        if (failing) reject({ ok: false, error: { code: "unavailable", message: "exec registry unreachable (simulated)" } });
        else resolve({ ok: true, data: clone(data), meta: { serverNow: now() } });
      }, LATENCY);
    });
  }

  window.MockApi = {
    now: now,
    getAgentTree: function () { return reply(tree); },
    listExecJobs: function () { return reply({ jobs: jobs }); },
    subscribe: function (fn) { listeners.push(fn); return function () { listeners = listeners.filter(function (f) { return f !== fn; }); }; },
    /* scenario controls (not part of the real contract) */
    startJob: function (owner, kind, elapsedSec) {
      var host = kind === "ssh" ? "w5090" : "local";
      var cmds = { shell: "sleep 300 && echo done", locked: "go vet ./... && go build ./cmd/...", ssh: "rsync -a ./dist/ w5090:/srv/dist/" };
      var job = { id: "j" + (++seq), owner: owner, kind: kind, state: "running", cmd: cmds[kind], cwd: "~/devenv", startedAt: now() - (elapsedSec || 0) * 1000, lane: kind === "shell" ? "" : kind === "ssh" ? "gpu0" : "build", host: host };
      jobs.push(job); emit(); return job.id;
    },
    skipToBoundary: function () {
      var changed = false;
      jobs.forEach(function (j) { var e = now() - j.startedAt; if (e < 60000 && e > 0) { j.startedAt = now() - 59000; changed = true; } });
      if (changed) emit();
    },
    advance: function (ms) { skew += ms; emit(); },
    reset: function () { T0 = Date.now(); skew = 0; seedOffsets(); emit(); },
    setFailing: function (v) { failing = !!v; emit(); }
  };

  /* reset helper: re-anchor the seed elapsed values to "now". */
  var seedElapsed = {};
  seedCopy.forEach(function (j) { seedElapsed[j.id] = Math.round((T0 - j.startedAt) / 1000); });
  function seedOffsets() {
    jobs = clone(seedCopy).map(function (j) { j.startedAt = T0 - seedElapsed[j.id] * 1000; return j; });
  }
})();
