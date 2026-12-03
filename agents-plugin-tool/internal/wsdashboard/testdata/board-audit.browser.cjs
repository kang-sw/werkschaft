// Standalone UI acceptance: build frontend, then set WS_PLAYWRIGHT_MODULE and run with Node.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const root = path.join(__dirname, '..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const locales = JSON.parse(read('../wsi18n/tables/en.json'));
const files = read('pages.go').match(/var cardsScriptFiles = \[\]string\{([\s\S]*?)\n\}/);
const cards = [...files[1].matchAll(/"([^"]+)"/g)].map(m => read('assets/' + m[1])).join('');
const css = read('../wswhiteboard/assets/page.css') + read('../wswhiteboard/assets/page-items.css') + read('assets/dashboard-board.css') + read('assets/dashboard-board-audit.css') + read('assets/dashboard-gallery.css');
const topic = name => `<section class="topic" data-topic="${name}"><div class="tophead"><div class="tbar"><span class="tname">${name}</span><button class="btn mini wb-topic-audit" hidden><svg class="i"><use href="#i-reload"/></svg></button><button class="btn mini tnote-toggle">✎</button></div></div><p>Board content</p></section>`;
let requests = [];
const server = http.createServer((req, res) => {
  if (req.url === '/board-audit.mjs') { res.setHeader('Content-Type', 'text/javascript'); res.end(read('assets/generated/board-audit.mjs')); return; }
  if (req.url?.endsWith('/board/audit')) {
    let body = ''; req.on('data', b => { body += b; }); req.on('end', () => {
      requests.push(JSON.parse(body));
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify({ status: 'running', topic: JSON.parse(body).topic || '', started_at: new Date().toISOString() }));
    }); return;
  }
  res.setHeader('Content-Type', 'text/html');
  res.end(`<!doctype html><html data-mode="live" data-rid="a" data-theme="dark" ${req.url.includes('remote') ? '' : 'data-sysopen'} data-board-audit-module="/board-audit.mjs"><head><style>${css}
    body { margin: 12px; } #board { width: 100%; } .bgal { display: none; }
    </style></head><body>${read('../wswhiteboard/assets/sprite.svg')}<div class="dbody"><div id="board" class="r-board">${topic('topic-a')}${topic('topic-b')}</div></div>
    <script>const strings=${JSON.stringify(locales)};window.wsT=(k,...args)=>(strings[k]||k).replace(/\\{(\\d+)\\}/g,(_,i)=>args[i]);</script>
    <script>${read('assets/gallery.js')}</script><script>${cards}</script><script>
    window.mountBoard=()=>WsCards.mount(document.getElementById('board'),{key:document.documentElement.dataset.rid,host:document.body,load:()=>null,save:()=>{},mode:()=>({width:innerWidth,tabs:false}),layout:()=>{},toolbar:{overview:()=>{},download:()=>{},files:{el:document.createElement('div'),shown:()=>{},hidden:()=>{}}}});
    window.emitAudit=state=>document.dispatchEvent(new CustomEvent('ws-board-audit',{detail:{rid:document.documentElement.dataset.rid,...state}}));
    ${req.url.includes('hydrate') ? "emitAudit({status:'proposals',topic:'topic-a',proposals:[]});" : ''}
    mountBoard();
    </script></body></html>`);
});
(async () => {
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const browser = await chromium.launch({ headless: true, executablePath: process.env.WS_CHROMIUM_EXECUTABLE || undefined });
  try {
    const page = await browser.newPage({ viewport: { width: 1100, height: 760 } }), errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.goto(`http://127.0.0.1:${server.address().port}`);
    const pill = page.locator('.board-audit'); await pill.waitFor();
    assert.equal(await page.locator('.board-acts-vdiv + #board-audit-slot').count(), 1);
    assert.equal(await page.locator('.wb-topic-audit + .tnote-toggle').count(), 2);
    await pill.click(); await page.waitForFunction(() => document.querySelector('.board-audit').dataset.state === 'running');
    assert.deepEqual(requests, [{}]);
    assert.equal(await page.locator('.wb-topic-audit:disabled').count(), 2);
    await page.evaluate(() => emitAudit({status:'clean',completed_at:new Date().toISOString()}));
    await page.locator('.board-audit-dismiss').click();
    await page.locator('[data-topic="topic-b"] .wb-topic-audit').click();
    await page.waitForFunction(() => document.querySelector('.board-audit-topic').textContent === 'topic-b');
    assert.deepEqual(requests.at(-1), {topic:'topic-b'});
    assert.equal(await page.locator('[data-topic="topic-b"] .wb-topic-audit[data-active]').count(), 1);
    assert.equal(await page.locator('[data-topic="topic-b"] .wb-topic-audit .i').evaluate(n => getComputedStyle(n).animationName), "board-audit-spin");
    // Hydration retains untrusted strings as text and renders every proposal field.
    await page.evaluate(() => emitAudit({status:'proposals',topic:'topic-b',proposals:[{topic:'topic-b',kind:'stale_item',item_id:42,evidence_entries:['e7','e9'],reason:'<img src=x onerror=alert(1)>',suggested_action:'Verify and close'}]}));
    await pill.click(); const pop = page.locator('.board-audit-pop'); await pop.waitFor({state:'visible'});
    assert.equal(await pop.locator('img').count(), 0);
    assert.match(await pop.textContent(), /Item 42/); assert.match(await pop.textContent(), /e7, e9/);
    assert.match(await pop.textContent(), /Stale item/); assert.match(await pop.textContent(), /Delivered to the lead/);
    assert.equal(await pop.locator('input,textarea').count(), 0);
    for (const width of [1100, 760, 440, 320]) {
      await page.setViewportSize({width,height:760});
      await page.waitForFunction(() => { const face=document.querySelector('.board-toolbar-face').getBoundingClientRect(), pill=document.querySelector('.board-audit').getBoundingClientRect();return pill.right<=face.right+1; });
      await page.waitForFunction(() => { const r=document.querySelector('.board-audit-pop').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth; });
    }
    await page.keyboard.press('Escape'); await pop.waitFor({state:'hidden'});
    assert.equal(await pill.evaluate(n=>n===document.activeElement), true);
    await pill.click(); await pop.getByRole('button',{name:'Run again',exact:true}).click();
    await page.waitForFunction(() => document.querySelector('.board-audit').dataset.state === 'running');
    assert.deepEqual(requests.at(-1), {topic:'topic-b'});
    // Warm navigation drops the old audit, and old-session events cannot repopulate it.
    await page.evaluate(() => { WsCards.unmount(); document.documentElement.dataset.rid='b'; mountBoard(); document.dispatchEvent(new CustomEvent('ws-board-audit',{detail:{rid:'a',status:'proposals',proposals:[]}})); });
    await page.waitForFunction(() => document.querySelector('.board-audit')?.dataset.state === 'idle');
    assert.equal(await page.locator('.board-audit-pop').count(), 1);
    const hydrated = await browser.newPage();
    await hydrated.goto(`http://127.0.0.1:${server.address().port}/?hydrate`);
    await hydrated.waitForFunction(() => document.querySelector('.board-audit')?.dataset.state === 'proposals');
    await hydrated.close();
    // Hold the module fetch at a fixture event, then deliver hydration while loading.
    const delayed = await browser.newPage(); let releaseImport;
    const importGate = new Promise(resolve => { releaseImport = resolve; });
    let importEntered; const entered = new Promise(resolve => { importEntered = resolve; });
    await delayed.route('**/board-audit.mjs', async route => { importEntered(); await importGate; await route.continue(); });
    await delayed.goto(`http://127.0.0.1:${server.address().port}`, { waitUntil: 'domcontentloaded' });
    await entered;
    await delayed.evaluate(() => emitAudit({status:'running',topic:'topic-a',started_at:new Date().toISOString()}));
    releaseImport();
    await delayed.waitForFunction(() => document.querySelector('.board-audit')?.dataset.state === 'running');
    assert.equal(await delayed.locator('.board-audit-topic').textContent(), 'topic-a'); await delayed.close();
    const remote = await browser.newPage();
    await remote.goto(`http://127.0.0.1:${server.address().port}/?remote`);
    assert.equal(await remote.locator('.board-audit-slot[hidden]').count(), 1);
    assert.equal(await remote.locator('.wb-topic-audit[hidden]').count(), 2); await remote.close();
    assert.deepEqual(errors, []);
    console.log('board audit browser: pill, topic scope, readonly proposals, responsive fit, rerun and session isolation passed');
  } finally { await browser.close(); await new Promise(resolve => server.close(resolve)); }
})().catch(e => { console.error(e); server.close(); process.exitCode = 1; });
