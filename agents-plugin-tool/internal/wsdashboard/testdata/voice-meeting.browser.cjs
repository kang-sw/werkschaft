// Offline Chromium acceptance using the real meeting capture bundle and UI.
// Build first: node frontend/build.mjs --install (from agents-plugin-tool).
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const root = path.resolve(__dirname, '../../..');
const assets = path.join(root, 'internal/wsdashboard/assets');
const read = name => fs.readFileSync(path.join(assets, name), 'utf8');
const locale = JSON.parse(fs.readFileSync(path.join(root, 'internal/wsi18n/tables/ko.json'), 'utf8'));
const evidence = process.env.WS_MEETING_CAPTURE || '/tmp/ws-meeting-overlay-dark.png';
let ended = false, keepalives = 0, stops = 0;
const errors = [];
const html = `<!doctype html><html data-theme="dark" data-hosted="1" data-sysopen="1" data-rid="fixture-lead">
<head><meta charset="utf-8"><link rel="stylesheet" href="/page.css"><link rel="stylesheet" href="/dashboard.css"><link rel="stylesheet" href="/voice.css">
<style>body{margin:0;padding:80px 32px;background:var(--wb-bg);color:var(--wb-fg);font:14px var(--wb-sans)}
main{max-width:620px;margin:0 auto}h1{font-size:18px;margin:0 0 16px}
.composer{position:relative;background:var(--wb-card);border-radius:12px;padding:12px;box-shadow:var(--wb-shadow-hi)}
.cfield{background:var(--wb-muted);border-radius:10px}textarea{width:100%;box-sizing:border-box;background:transparent;border:0;color:var(--wb-fg);padding:12px;resize:none}.cfoot{padding-top:8px}</style></head>
<body><main><h1>회의록</h1><div id="composer" class="composer"><div class="cfield"><textarea id="ctext" placeholder="메시지 입력"></textarea></div><div class="cfoot"><button id="cvox" class="cvox">●</button></div></div></main>
<script>const translations=${JSON.stringify(locale)};function wsT(k){return translations[k]||k;}</script>
<script src="/chunker.js"></script><script src="/fixture.js"></script><script src="/meeting.js"></script></body></html>`;
const fixture = `
window.fixtureClock = 0; window.fixtureHidden = false; window.fixtureTimers = new Map();
window.fixtureTracksStopped = 0; window.fixtureCapturesStopped = 0; window.nativeCalls = [];
window.werkschaftMeetingRecording = {
 start: async () => { nativeCalls.push("start"); return {token:"fixture-token"}; },
 heartbeat: async token => nativeCalls.push("heartbeat:"+token),
 stop: async token => nativeCalls.push("stop:"+token)
};
window.WsVoiceInput = {hasActiveRecorderLock:()=>false,
 discoverCapabilities:async()=>({eligible:(await fetch("/api/voice/capabilities")).ok})};
const realCreate = WsVoiceChunker.createMeetingSession;
window.WsVoiceChunker = { ...WsVoiceChunker, createMeetingSession: opts => realCreate({...opts,
 now:()=>fixtureClock,
 every:(ms,fn)=>{fixtureTimers.set(ms,fn);return ()=>fixtureTimers.delete(ms);},
 visibility:{get hidden(){return fixtureHidden;},subscribe(fn){window.fixtureVisibility=fn;return ()=>{window.fixtureVisibility=null;};}},
 mediaDevices:{getUserMedia:async()=>({getTracks:()=>[{stop(){fixtureTracksStopped++;}}]})},
 capture:async(stream,options)=>{window.fixtureFrame=options.onFrame;return {stop(){fixtureCapturesStopped++;stream.getTracks().forEach(t=>t.stop());}};}
}) };
window.fixtureSpeech = () => {
 const speech = new Float32Array(8000);
 for (let i=0;i<speech.length;i++) speech[i]=.2*Math.sin(2*Math.PI*1000*i/16000);
 fixtureFrame(speech,16000);
 fixtureFrame(new Float32Array(16000),16000);
};
`;
const server = http.createServer((req, res) => {
  const url = req.url;
  if (url.startsWith('/api/voice/')) {
    req.resume(); res.setHeader('Content-Type', 'application/json');
    if (url.endsWith('/capabilities')) { res.end('{}'); return; }
    if (url.endsWith('/start')) { ended = false; res.end('{"meeting_id":"fixture-meeting"}'); return; }
    if (url.endsWith('/keepalive')) keepalives++;
    if (url.endsWith('/stop')) stops++;
    if (ended) { res.statusCode = 410; res.end('{"error":"meeting_ended"}'); return; }
    res.end(url.endsWith('/transcribe') ? JSON.stringify({
      text: 'fixture', diarized: true, segments: [{ speaker: 'speaker_2', text: '다음 주 출시 일정과 검증 결과를 확인하고 담당자별 후속 작업을 정리하겠습니다. 긴 발화 미리보기는 한 줄로 표시됩니다.' }],
      meeting: { utterances: 17, speakers: 3 }
    }) : '{}');
    return;
  }
  const files = { '/': html, '/voice.css': read('dashboard-voice.css'),
    '/dashboard.css': ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css'].map(read).join(''), '/meeting.js': read('dashboard-voice-meeting.js'), '/chunker.js': read('generated/voice-chunker-classic.mjs'), '/fixture.js': fixture,
    '/page.css': fs.readFileSync(path.join(root, 'internal/wswhiteboard/assets/page.css'), 'utf8') };
  if (!(url in files)) { res.statusCode = 404; res.end(); return; }
  res.setHeader('Content-Type', url.endsWith('.css') ? 'text/css' : url.endsWith('.js') ? 'text/javascript' : 'text/html');
  res.end(files[url]);
});
let browser;
(async () => {
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  assert.notEqual(server.address().port, 29417);
  browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({ viewport: { width: 900, height: 480 } });
  page.on('pageerror', e => errors.push(String(e)));
  await page.goto('http://127.0.0.1:' + server.address().port);
  await page.locator('#cvox').click({ button: 'right' });
  await page.getByRole('menuitem', { name: '회의록 모드 시작' }).click();
  await page.locator('.voice-meeting[data-state="active"]').waitFor();
  assert.equal(await page.locator('#composer').getAttribute('data-ws-meeting-active'), '1');
  const hit = await page.locator('.cfoot').evaluate(el => {
    const r = el.getBoundingClientRect(), target = document.elementFromPoint(r.left + 15, r.top + 15);
    return !!target.closest('.voice-meeting');
  });
  assert(hit, 'overlay covers the mic foot as well as the input');
  await page.evaluate(() => fixtureSpeech());
  await page.waitForFunction(() => document.querySelector('.voice-meeting-preview').textContent.includes('다음 주'));
  await page.evaluate(() => { fixtureClock = 125000; fixtureTimers.get(1000)(); });
  assert.deepEqual(await page.locator('.voice-meeting-stat b').allTextContents(), ['02:05', '17', '3']);
  const style = await page.locator('.voice-meeting').evaluate(el => {
    const c = getComputedStyle(el), p = getComputedStyle(el.querySelector('.voice-meeting-preview'));
    return { bg: c.backgroundColor, ink: c.color, border: c.borderTopWidth, preview: p.textOverflow, wrap: p.whiteSpace };
  });
  assert.deepEqual(style, { bg: 'rgb(30, 32, 36)', ink: 'rgb(231, 231, 228)', border: '0px', preview: 'ellipsis', wrap: 'nowrap' });
  await page.screenshot({ path: evidence });
  await page.getByRole('button', { name: '일시 정지', exact: true }).click();
  assert(await page.evaluate(() => fixtureCapturesStopped > 0 && fixtureTracksStopped > 0));
  assert.equal(await page.evaluate(() => fixtureTimers.has(1000)), false);
  await Promise.all([page.waitForResponse(r => r.url().endsWith('/keepalive')), page.evaluate(() => fixtureTimers.get(300000)())]);
  assert.equal(keepalives, 1, 'paused meeting keeps alive');
  await page.getByRole('button', { name: '재개', exact: true }).click();
  await page.locator('.voice-meeting[data-state="active"]').waitFor();
  await page.evaluate(() => { fixtureHidden = true; fixtureVisibility(); });
  assert.equal(await page.evaluate(() => fixtureTimers.has(1000)), false);
  const before = await page.evaluate(() => fixtureCapturesStopped);
  await page.evaluate(() => fixtureSpeech());
  assert.equal(await page.evaluate(() => fixtureCapturesStopped), before, 'hidden capture remains live');
  await page.evaluate(() => { fixtureHidden = false; fixtureClock += 9000; fixtureVisibility(); });
  assert.equal(await page.evaluate(() => fixtureTimers.has(1000)), true);
  ended = true;
  await Promise.all([page.waitForResponse(r => r.url().endsWith('/keepalive') && r.status() === 410), page.evaluate(() => fixtureTimers.get(300000)())]);
  await page.getByRole('status').filter({ hasText: '다른 곳에서 회의가 종료되었습니다.' }).waitFor();
  assert.equal(await page.locator('.voice-meeting').count(), 0);
  assert.equal(await page.locator('#composer').getAttribute('data-ws-meeting-active'), null);
  assert(await page.evaluate(() => !document.getElementById('cvox').inert && fixtureTimers.size === 0));
  assert(await page.evaluate(() => nativeCalls.includes('stop:fixture-token')));
  await page.locator('#cvox').click({ button: 'right' });
  await page.getByRole('menuitem', { name: '회의록 모드 시작' }).click();
  await page.locator('.voice-meeting[data-state="active"]').waitFor();
  await Promise.all([page.waitForResponse(r => r.url().endsWith('/stop')), page.evaluate(() => window.dispatchEvent(new Event('pagehide')))]);
  assert.equal(stops, 1, 'pagehide sends daemon stop');
  assert.deepEqual(errors, []);
  console.log('PASS: real capture/response counters; dark tonal surfaces; mic hit-test; paused keepalive; hidden timer; 410 teardown; pagehide. Capture: ' + evidence);

})().catch(e => { console.error(e.stack); process.exitCode = 1; }).finally(async () => {
  if (browser) await browser.close();
  await new Promise(resolve => server.close(resolve));
});
