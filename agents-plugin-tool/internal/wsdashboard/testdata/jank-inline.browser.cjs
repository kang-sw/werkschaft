// Optional real-browser contract: WS_JANK_BROWSER points to Chrome/Edge.
// Uses native CDP/WebSocket, without a browser-test package or runtime dependency.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const http = require('node:http');
const crypto = require('node:crypto');
const { spawn } = require('node:child_process');

test('inline sourceURL must be absolute and LoAF positions are relative to script body', { skip: !process.env.WS_JANK_BROWSER, timeout: 20000 }, async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-jank-browser-'));
  const recorder = require('./asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-jank.js');
  const body = '\n// uneven source lines\nfunction slow() {\n  const end = performance.now() + 450;\n  while (performance.now() < end) {}\n  document.body.style.color = "red";\n}\nsetTimeout(slow, 200);\n';
  const hash = crypto.createHash('sha256').update(body).digest('hex');
  const file = 'dashboard-inline-' + hash.slice(0, 24) + '.js';
  const starts = [0];
  for (let i = 0; i < body.length; i++) if (body[i] === '\n') starts.push(i + 1);
  const range = { file: 'inline-fixture.js', startChar: 0, endChar: body.length, startLine: 1, endLine: starts.length, lineStarts: starts };
  const map = { bundleHash: hash, inlineHash: hash, inlineScriptFile: file, inlineFiles: [range] };
  const server = http.createServer((req, res) => {
    const origin = 'http://127.0.0.1:' + server.address().port;
    const annotation = req.url === '/relative' ? '/s/' + file : origin + '/s/' + file;
    res.writeHead(200, { 'Content-Type': 'text/html' });
    res.end('<html><body>probe<script>window.wsSourceMap=' + JSON.stringify(map) + ';</script><script>' + recorder + '</script><script>' + body + '\n//# sourceURL=' + annotation + '\n</script></body></html>');
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const url = 'http://127.0.0.1:' + server.address().port;
  const child = spawn(process.env.WS_JANK_BROWSER, ['--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--remote-debugging-port=0', '--user-data-dir=' + dir, url], { windowsHide: true, stdio: 'ignore' });
  let socket, call;
  try {
    let port;
    for (let i = 0; i < 100; i++) {
      await new Promise(resolve => setTimeout(resolve, 100));
      try { port = fs.readFileSync(path.join(dir, 'DevToolsActivePort'), 'utf8').split('\n')[0]; break; } catch {}
    }
    assert.ok(port, 'browser starts');
    const targets = await (await fetch('http://127.0.0.1:' + port + '/json')).json();
    const page = targets.find(t => t.type === 'page' && t.url.startsWith(url));
    assert.ok(page, 'fixture page exists');
    socket = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = reject; });
    let sequence = 0;
    const pending = new Map();
    socket.onmessage = e => { const m = JSON.parse(e.data); if (pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); } };
    call = (method, params = {}) => { const id = ++sequence; const result = new Promise(resolve => pending.set(id, resolve)); socket.send(JSON.stringify({ id, method, params })); return result; };
    async function snapshot() {
      const result = await call('Runtime.evaluate', { expression: 'typeof WsJank === "undefined" ? null : JSON.stringify(WsJank.getStalls())', returnByValue: true });
      return result.result.result.value ? JSON.parse(result.result.result.value) : [];
    }
    let script;
    for (let i = 0; i < 80 && !script; i++) {
      await new Promise(resolve => setTimeout(resolve, 100));
      script = (await snapshot()).flatMap(s => s.scripts).find(s => s.fn === 'slow');
    }
    assert.ok(script, 'absolute sourceURL retains LoAF script attribution');
    assert.equal(script.attribution, 'exact-inline-bundle');
    assert.equal(script.localLine, 3);
    assert.equal(script.loc, 'inline-fixture.js:3');
    assert.equal(script.rawCharOffset, body.indexOf('()'), 'V8 function entry offset belongs to script body');
    assert.equal(script.sameWindow, true);
    await call('Page.navigate', { url: url + '/relative' });
    await new Promise(resolve => setTimeout(resolve, 1500));
    assert.equal((await snapshot()).flatMap(s => s.scripts).some(s => s.fn === 'slow'), false, 'relative sourceURL suppresses attribution in Chromium');
    console.log('browser=' + (await call('Browser.getVersion')).result.product + '; exact-inline-bundle at inline-fixture.js:3; relative sourceURL suppresses scripts');
  } finally {
    if (call) { try { await call('Browser.close'); } catch {} }
    if (socket) socket.close();
    child.kill(); child.unref();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    // The browser owns profile handles until shutdown; leave the temporary
    // profile to the OS rather than adding retries to the test's critical path.
  }
});
