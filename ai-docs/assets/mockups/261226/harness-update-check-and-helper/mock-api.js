/* mock-api.js — decoupled adapter mirroring the intended harness-update API.
   Envelope: { ok:true, data } | { ok:false, error:{ code, message, detail? } }.
   UI code (app.js) only talks to window.HarnessApi; swap this file for fetch() calls in production.
   Proposed endpoints (mock names -> real):
     getStatus        GET  /api/harness/versions
     checkNow         POST /api/harness/versions/check
     setAutoCheck     PUT  /api/harness/versions/auto-check   {enabled}
     stopHarness      POST /api/harness/{name}/stop           (Runner.StopTree + holder/shard stop + binary-path zero-survivor check)
     runUpdate        POST /api/harness/{name}/update         (known installers only)
     rescan           POST /api/harness/{name}/rescan
*/
(function () {
  const H = 3600e3;
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const ok = (data) => ({ ok: true, data: JSON.parse(JSON.stringify(data)) });
  const err = (code, message, detail) => ({ ok: false, error: { code, message, detail } });

  const BASE = () => ({
    autoCheck: true,
    checkedAt: Date.now() - 4 * H,
    ttlMs: 24 * H,
    harnesses: [
      { name: 'claude', current: '2.1.14', latest: '2.1.18', installer: 'npm', oneClick: true,
        binPath: 'C:\\Users\\kang\\AppData\\Roaming\\npm\\claude.cmd',
        sessions: [{ id: 's-7f2a', title: 'devenv · 목업 하네스 업데이트' }, { id: 's-31c9', title: 'wsdashboard 리팩터' }],
        subagents: ['explore-a1', 'worker-b4', 'reviewer-c2'] },
      { name: 'codex', current: '0.19.0', latest: '0.20.1', installer: null, oneClick: false,
        binPath: 'C:\\Users\\kang\\.codex\\bin\\codex.exe',
        sessions: [{ id: 's-aa01', title: 'ws-mcp 번들 검증' }], subagents: [] },
      { name: 'agy', current: '1.8.2', latest: '1.8.2', installer: 'brew', oneClick: true,
        binPath: '/opt/homebrew/bin/agy', sessions: [], subagents: [] },
    ],
  });

  let state = BASE();
  let failLock = false;       // scenario: external process holds the binary
  let lockAttempts = 0;

  function applyScenario(name) {
    state = BASE(); failLock = false; lockAttempts = 0;
    if (name === 'none') {
      state.harnesses.forEach((h) => { h.current = h.latest; h.sessions = h.sessions; });
    }
    if (name === 'error' || name === 'coexist') failLock = true;
    return ok(state);
  }

  const find = (n) => state.harnesses.find((h) => h.name === n);

  window.HarnessApi = {
    async setScenario(name) { await sleep(20); return applyScenario(name); },
    async getStatus() { await sleep(60); return ok(state); },
    async checkNow() {
      await sleep(700);
      state.checkedAt = Date.now();
      return ok(state);
    },
    async setAutoCheck(enabled) { await sleep(40); state.autoCheck = !!enabled; return ok(state); },
    /** Consent must be passed explicitly; the server refuses otherwise. Conversations stay resumable. */
    async stopHarness(name, { consent }) {
      if (!consent) return err('consent_required', '중단 동의가 필요합니다.');
      const h = find(name); if (!h) return err('not_found', name);
      await sleep(650); // StopTree
      await sleep(650); // binary-path zero-survivor check
      if (failLock && lockAttempts === 0) {
        lockAttempts++;
        return err('binary_locked', '바이너리가 아직 잠겨 있습니다.',
          { pid: 18244, process: 'Code.exe (VS Code 터미널)', path: h.binPath });
      }
      return ok({ stopped: h.sessions.length + h.subagents.length, resumable: true });
    },
    async runUpdate(name) {
      const h = find(name); if (!h) return err('not_found', name);
      if (!h.oneClick) return err('unsupported_installer', '알 수 없는 설치 수단입니다. 수동 업데이트가 필요합니다.');
      await sleep(1100);
      h.current = h.latest;
      return ok(h);
    },
    async rescan(name) {
      const h = find(name); if (!h) return err('not_found', name);
      await sleep(800);
      h.current = h.latest; // mock: user finished the manual update
      return ok(h);
    },
  };
})();
