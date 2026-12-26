/* mock-api.js — decoupled adapter for the unified update popover.
   Envelope: { ok:true, data } | { ok:false, error:{ code, message, detail? } }.
   UI code (app.js) only talks to window.UpdateApi; swap for fetch() in production.
   Proposed endpoints:
     getStatus        GET  /api/updates
     checkNow         POST /api/updates/check
     desktopAction    POST /api/updates/desktop/{check|download|restart}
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
    desktop: { current: '0.57.0-canary.1', latest: '0.57.0-canary.2', channel: 'canary', phase: 'available' },
    harnesses: [
      { name: 'claude', current: '2.1.4', latest: '2.1.7', cmd: 'npm i -g @anthropic-ai/claude-code@latest',
        sessions: ['devenv · 통합 업데이트', 'wsdashboard 리팩터'] },
      { name: 'codex', current: '0.19.0', latest: '0.20.1', cmd: 'npm i -g @openai/codex@latest',
        sessions: ['ws-mcp 번들 검증'] },
      { name: 'agy', current: '1.8.2', latest: '1.8.2', cmd: 'brew upgrade agy', sessions: [] },
    ],
    daemon: { version: '0.57.0-dev', pending: true },
    packs: { updatable: 1 },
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
      if (name === 'error') failOnce = true;
      return ok(state);
    },
    async getStatus() { await sleep(30); return ok(state); },
    async checkNow() { await sleep(700); state.checkedAt = Date.now(); return ok(state); },
    async desktopAction(kind) {
      await sleep(kind === 'download' ? 1400 : 500);
      if (kind === 'download') state.desktop.phase = 'ready';
      if (kind === 'restart') { state.desktop.current = state.desktop.latest; state.desktop.phase = 'latest'; }
      return ok(state);
    },
    async stopHarness(name) {
      await sleep(900);
      return ok({ stopped: (state.harnesses.find((h) => h.name === name) || { sessions: [] }).sessions.length });
    },
    async runUpdate(name) {
      const h = state.harnesses.find((x) => x.name === name);
      if (!h) return err('not_found', name);
      await sleep(1300);
      if (failOnce) { failOnce = false; return err('binary_locked', '실행 파일이 아직 사용 중입니다.'); }
      h.current = h.latest;
      return ok(state);
    },
    async restartDaemon() { await sleep(900); state.daemon.pending = false; return ok(state); },
  };
})();
