/* mock-api.js — decoupled adapter for the unified update popover (rev3).
   Envelope: { ok:true, data } | { ok:false, error:{ code, message } }.
   UI code (app.js) only talks to window.UpdateApi; swap for fetch() in production.
   Proposed endpoints:
     getStatus        GET  /api/updates
     checkNow         POST /api/updates/check
     desktopAction    POST /api/updates/desktop/{download|restart}          (stable track — the primary button)
                      POST /api/updates/desktop/canary/{download|restart}   (opt-in, one-shot; never changes the tracked channel)
     stopHarness      POST /api/harness/{name}/stop
     runUpdate        POST /api/harness/{name}/update
     restartDaemon    POST /api/daemon/restart
*/
(function () {
  const H = 3600e3;
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const ok = (d) => ({ ok: true, data: JSON.parse(JSON.stringify(d)) });
  const err = (code, message) => ({ ok: false, error: { code, message } });

  const BASE = () => ({
    checkedAt: Date.now() - 2 * H,
    checkError: false,
    desktop: { current: '0.56.2', latest: '0.57.0', phase: 'available', canary: { version: '0.57.0-canary.1', phase: 'idle' } },
    harnesses: [
      { name: 'claude', label: 'Claude', current: '2.1.4', latest: '2.1.7', cmd: 'npm i -g @anthropic-ai/claude-code@latest',
        sessions: ['devenv · 통합 업데이트', 'wsdashboard 리팩터'] },
      { name: 'codex', label: 'Codex', current: '0.19.0', latest: '0.20.1', cmd: 'npm i -g @openai/codex@latest',
        sessions: ['ws-mcp 번들 검증'] },
      { name: 'agy', label: 'AGY', current: '1.8.2', latest: '1.8.2', cmd: 'brew upgrade agy', sessions: [] },
    ],
    daemon: { version: '0.57.0-dev', pending: true },
    packs: { updatable: 1, total: 4 },
  });

  let state = BASE();
  let failOnce = false;

  window.UpdateApi = {
    async setScenario(name) {
      state = BASE(); failOnce = false;
      if (name === 'latest') {
        state.desktop.current = state.desktop.latest; state.desktop.phase = 'latest';
        state.harnesses.forEach((h) => { h.current = h.latest; });
        state.daemon.pending = false; state.packs.updatable = 0;
      }
      if (name === 'error') { failOnce = true; state.checkError = true; }
      return ok(state);
    },
    async getStatus() { await sleep(30); return ok(state); },
    async checkNow() { await sleep(900); state.checkedAt = Date.now(); state.checkError = false; return ok(state); },
    async desktopAction(kind) {
      await sleep(kind.indexOf('download') >= 0 ? 1500 : 600);
      const d = state.desktop;
      if (kind === 'download') d.phase = 'ready';
      if (kind === 'restart') { d.current = d.latest; d.phase = 'latest'; }
      if (kind === 'canary-download') d.canary.phase = 'ready';
      return ok(state);
    },
    async stopHarness(name) {
      await sleep(900);
      return ok({ stopped: (state.harnesses.find((h) => h.name === name) || { sessions: [] }).sessions.length });
    },
    async runUpdate(name) {
      const h = state.harnesses.find((x) => x.name === name);
      if (!h) return err('not_found', name);
      await sleep(1500);
      if (failOnce) { failOnce = false; return err('binary_locked', '실행 파일이 아직 사용 중입니다.'); }
      h.current = h.latest;
      return ok(state);
    },
    async restartDaemon() { await sleep(900); state.daemon.pending = false; return ok(state); },
  };
})();
