const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const delivery = fs.readFileSync(path.join(__dirname, 'assets/dashboard-composer-delivery.js'), 'utf8');
const gate = delivery.slice(delivery.indexOf('  var studioSendPending'), delivery.indexOf('  function sendMessageNow()'));
function fixture(studio) {
  let sends = 0, imports = 0, rejectImport, resolveImport, timeout;
  const warnings = [], posted = [];
  const module = new Promise((resolve, reject) => { resolveImport = resolve; rejectImport = reject; });
  const context = vm.createContext({
    location: { search: studio ? '?compact=1&studio=1' : '?compact=1', origin: 'http://studio' },
    window: { parent: { postMessage: m => posted.push(m) } },
    setTimeout: f => { timeout = f; return 1; }, clearTimeout() {},
    loadAuthor: () => { imports++; return module; },
    noteWarn: m => warnings.push(m), sendMessageNow: () => { sends++; },
  });
  vm.runInContext(gate.replace('import("/s/companion-rig-studio-author.mjs")', 'loadAuthor()'), context);
  return { send: () => context.sendMessage(), resolveImport, rejectImport, timeout: () => timeout(),
    get sends() { return sends; }, get imports() { return imports; }, warnings, posted };
}
const settle = () => new Promise(resolve => setImmediate(resolve));
test('ordinary send is immediate with zero module import', () => {
  const f = fixture(false); f.send(); assert.equal(f.sends, 1); assert.equal(f.imports, 0);
});
test('Studio waits before draft/outbox/command mutations and prevents duplicate sends', async () => {
  const f = fixture(true); let ack;
  f.send(); f.send(); assert.equal(f.sends, 0); assert.equal(f.imports, 1);
  f.resolveImport({ requestStudioBeforeSend: () => new Promise(resolve => { ack = resolve; }) });
  await settle(); assert.equal(f.sends, 0); ack(); await settle(); assert.equal(f.sends, 1);
});
test('failed flush or import timeout aborts with draft untouched and reports parent banner', async () => {
  for (const mode of ['conflict', 'import-timeout', 'network']) {
    const f = fixture(true); f.send();
    if (mode === 'import-timeout') f.timeout();
    else if (mode === 'network') f.rejectImport(new Error('network'));
    else f.resolveImport({ requestStudioBeforeSend: () => Promise.reject(new Error('409 conflict')) });
    await settle(); assert.equal(f.sends, 0); assert.equal(f.warnings.length, 1);
    assert.equal(f.posted[0].wsCompanionCompact, 'save-error');
    if (mode === 'import-timeout') {
      f.resolveImport({ requestStudioBeforeSend: () => Promise.resolve() });
      await settle(); assert.equal(f.sends, 0);
    }
  }
});
