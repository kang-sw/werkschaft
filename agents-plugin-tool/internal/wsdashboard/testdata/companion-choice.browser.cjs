// Chromium contract for the compact Companion Brain choice on the real
// composer card (dashboard-leads.js composerAdapter, dashboard-lead-hero.js
// presets), beside the unchanged ordinary main composer.
// argv[2] keeps the captures (dark and light).
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { assetBundle, pillsMarkup } = require('./composer-meter-fixture.cjs');
const A = n => fs.readFileSync(path.join(__dirname, '../assets', n), 'utf8');
const B = assetBundle(), out = process.argv[2] || '/tmp/companion-choice-shots';
const choices = { harnesses: [
  { harness: 'claude', available: true, harness_switch: true, models: [{ id: 'model-0' }, { id: 'model-1' }, { id: 'model-2', efforts: ['low'] }], efforts: ['low', 'medium', 'high'] },
  { harness: 'codex', available: true, harness_switch: true, models: [{ id: 'target-model', provider: 'vendor' }], efforts: ['low', 'high'] },
  { harness: 'werk', available: true, harness_switch: true, models: [{ id: 'werk-model' }], efforts: [], model_providers: ['router'] }
] };
const OPTIONS = [
  { value: 'auto', kind: 'auto', harness: 'claude', model: 'model-0', effort: 'high' },
  { value: 'claude.large', kind: 'tier', harness: 'claude', model: 'model-1', effort: 'high' },
  { value: 'brain', kind: 'alias', target: 'codex.large', harness: 'codex', model: 'target-model', effort: 'high' }
];
const AUTO = { configured: 'auto', harness: 'claude', model: 'model-0', effort: 'high', available: true };
const perm = A('dashboard-lead-permissions.js');
const helpers = perm.slice(perm.indexOf('  function leadModelKey('), perm.indexOf('  function leadOptions('));
const leads = A('dashboard-leads.js');
const composer = leads.slice(leads.indexOf('  var composerTrigger'), leads.indexOf('  if (typeof onSessionReset', leads.indexOf('  var composerTrigger')));
const prelude = (compact) => `
var doc=document,root=document.documentElement,rid="sess1",leadActions=new Set(),supChoices=null,leadEpoch=0,compact=${compact};
var lead={st:{id:rid,lead:true,can_control:true,backend:"claude",model:"model-0",effort:"high",status:"idle",companion_role:"companion-work"}};
var seq=0,leadFetches=0;
function $(id){return document.getElementById(id);}
function mk(tag,cls,text){var el=document.createElement(tag);if(cls)el.className=cls;if(text!=null)el.textContent=text;return el;}
function rpBtn(cls,text){var el=mk("button",cls,text);el.type="button";return el;}
function rpId(){return "field-"+(++seq);}
function gIcon(n){var svg=document.createElementNS("http://www.w3.org/2000/svg","svg"),use=document.createElementNS(svg.namespaceURI,"use");svg.setAttribute("class","i");use.setAttribute("href","#l-"+(n==="chev"?"chevron-down":n));svg.appendChild(use);return svg;}
function luIcon(n){return gIcon(n);}
function permHarness(k){return k;}
function supHarness(k){return supChoices && supChoices.harnesses.find(h=>h.harness===k);}
function leadGone(st){return st.status==="closed" || st.status==="handed_off";}
function leadWorking(){return false;}
function leadErr(status,txt){return txt || "HTTP "+status;}
function toast(){}
function leadFetch(){leadFetches++;}
function leadDraw(){composerSync(lead.st);}
function leadChoices(done){fetch("/support/choices").then(r=>r.json()).then(v=>{supChoices=v;done();});}
function tkFetch(url,_o,done){fetch(url).then(async r=>{var txt=await r.text(),v=null;try{v=JSON.parse(txt);}catch(e){}done(r.status,v,txt);});}
function railPost(url,body,done){fetch(url,{method:"POST",body:JSON.stringify(body)}).then(async r=>{var txt=await r.text(),v=null;try{v=JSON.parse(txt);}catch(e){}done(r.status,v,txt);});}
`;
function html(theme, compact) {
  return '<!doctype html><html data-theme="' + theme + '" ' + (compact ? 'data-compact="1"' : '') + ' data-can-edit-settings="1"><head><style>' + B.css +
    'body{margin:0;background:var(--wb-bg);color:var(--wb-fg);font:12px var(--wb-sans)} .fixture-composer{position:fixed;bottom:12px;left:12px;right:12px}</style></head><body>' + B.sprite +
    '<div class="fixture-composer cfoot">' + pillsMarkup({ model: 'model-0', effort: 'high', canEdit: true }) + '</div></body></html>';
}
// The fixture daemon: choices, the saved readback, and the choice routes.
// ctl.hold delays the next answer; ctl.status/ctl.role shape it.
async function mount(page, theme, compact, ctl) {
  const posts = [], reads = [];
  let st = { id: 'sess1', lead: true, can_control: true, backend: 'claude', model: 'model-0', effort: 'high', status: 'idle', companion_role: 'companion-work' };
  await (page.page ? page.page() : page).route('http://selector.test/**', async route => {
    const req = route.request(), url = new URL(req.url());
    let body = choices, status = 200;
    if (url.pathname === '/api/companion/agents') { reads.push(url.pathname); body = { resolved_agents: { work: ctl.work, body: { configured: 'auto' }, options: OPTIONS } }; }
    if (req.method() === 'POST') {
      const payload = req.postDataJSON();
      posts.push({ path: url.pathname, body: payload });
      if (ctl.hold) await ctl.hold;
      status = ctl.status;
      if (status === 200) {
        const preset = payload.preset && OPTIONS.find(o => o.value === payload.preset);
        const next = preset ? { backend: preset.harness, model: preset.model, effort: preset.effort } : { backend: payload.harness || st.backend, model: payload.model ?? st.model, effort: payload.effort ?? st.effort };
        st = { ...st, ...(url.pathname.endsWith('/settings') ? payload : next) };
        body = ctl.role ? st : { ...st, companion_role: undefined };
        if (url.pathname.endsWith('/companion-choice')) ctl.work = preset ? { configured: preset.value, harness: preset.harness, model: preset.model, effort: preset.effort, available: true } : { direct: true, harness: st.backend, model: st.model, effort: st.effort, available: true };
      } else body = { error: 'conflict' };
    }
    await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
  });
  await page.goto('http://selector.test/'); await page.setContent(html(theme, compact));
  await page.evaluate(en => { window.wsT = (k, ...a) => (en[k] || k).replace(/\{(\d+)\}/g, (_, i) => a[i]); }, B.en);
  await page.addScriptTag({ content: prelude(compact) + helpers + A('dashboard-harness-switch.js') + A('dashboard-lead-hero.js') + A('dashboard-harness-popover.js') + composer });
  return { posts, reads };
}
async function within(loc, w, h) {
  const b = await loc.boundingBox();
  assert(b && b.x >= 7 && b.y >= 7 && b.x + b.width <= w - 7 && b.y + b.height <= h - 7, JSON.stringify(b));
  assert.equal(await loc.evaluate(e => e.scrollWidth <= e.clientWidth + 1), true, 'no horizontal overflow');
}
function deferred() { let release; const p = new Promise(r => { release = r; }); return { p, release }; }

(async () => {
  fs.mkdirSync(out, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      // --- compact Companion frame ---------------------------------------
      const top = await browser.newPage({ viewport: { width: 320, height: 640 } });
      await top.setContent('<iframe style="border:0;width:320px;height:640px;position:fixed;inset:0"></iframe>');
      const page = await (await top.locator('iframe').elementHandle()).contentFrame();
      const errors = []; top.on('pageerror', e => { errors.push(e.message); console.error('PAGE ERROR', e.message); });
      const ctl = { hold: null, status: 200, role: true, work: { ...AUTO } };
      const { posts, reads } = await mount(page, theme, true, ctl);
      const trigger = page.locator('#composer-harness'), portal = page.locator('#harness-popover');
      const preset = v => page.locator(`[data-hs-preset="${v}"]`);
      const statusLine = page.locator('[data-hs-status="1"]'), errLine = page.locator('[data-hs-error="1"]');
      const checked = () => page.locator('[data-hs-preset][aria-checked="true"]').getAttribute('data-hs-preset');
      await page.evaluate(() => { window.__saved = []; const c = new BroadcastChannel('ws-companion-choice'); c.onmessage = e => window.__saved.push(e.data); });

      // Navigation: the Messenger's request opens the card once; it never posts.
      await page.evaluate(() => companionRequestPicker());
      await preset('auto').waitFor();
      assert.equal(await portal.isVisible(), true);
      await page.evaluate(() => companionRequestPicker());
      assert.equal(await portal.isVisible(), true, 'a repeat request keeps the card open');
      assert.equal(posts.length, 0, 'opening the picker wakes nothing');
      assert.equal(await page.locator('[data-hs-presets="1"]').isVisible(), true);
      assert.deepEqual(await page.locator('[data-hs-preset]').evaluateAll(n => n.map(b => b.dataset.hsPreset)), ['auto', 'claude.large', 'brain']);
      assert.equal(await checked(), 'auto');
      assert.equal(await page.locator('[data-hs-target]').count(), 3);
      await within(portal, 320, 640);
      await portal.screenshot({ path: path.join(out, 'companion-picker-' + theme + '.png') });

      // A same-harness preset: saving, rapid picks refused, then accepted.
      const gate = deferred(); ctl.hold = gate.p;
      await preset('claude.large').click();
      await page.locator('[data-hs-status="1"].is-pending').waitFor();
      assert.match(await statusLine.textContent(), /Saving/);
      assert.equal(await preset('auto').isDisabled(), true);
      assert.equal(await trigger.isDisabled(), true);
      await page.evaluate(() => { document.querySelector('[data-hs-preset="auto"]').click(); composerAdapter.choosePreset('auto'); });
      assert.equal(posts.length, 1, 'no second request while saving');
      ctl.hold = null; gate.release();
      await page.waitForFunction(() => lead.st.model === 'model-1');
      await page.waitForFunction(() => window.__saved.length === 1);
      await page.waitForFunction(() => document.querySelector('[data-hs-preset="claude.large"]').getAttribute('aria-checked') === 'true');
      assert.equal(await statusLine.isVisible(), false);
      assert.deepEqual(posts[0], { path: '/agents/sess1/companion-choice', body: { preset: 'claude.large' } });

      // A refused save shows its error and stays actionable.
      ctl.status = 409;
      await preset('auto').click();
      await errLine.waitFor();
      assert.equal(await preset('auto').isEnabled(), true);
      assert.equal(await trigger.isEnabled(), true);
      ctl.status = 200;
      // An answer without the role (an older daemon) is not the saved choice.
      ctl.role = false;
      await preset('auto').click();
      await page.waitForFunction(() => /did not confirm/.test(document.querySelector('[data-hs-error="1"]').textContent));
      assert.equal(await page.evaluate(() => lead.st.model), 'model-1', 'the role-less answer is not shown');
      assert.equal(await page.evaluate(() => window.__saved.length), 1);
      ctl.role = true;

      // The harness default is an explicit direct choice, distinct from auto.
      await page.locator('.lmenu-model-trig').click();
      await page.locator('[data-model-id=""]').click();
      await page.waitForFunction(() => lead.st.model === '');
      assert.deepEqual(posts.at(-1).body, { harness: 'claude', model: '', effort: 'high' });
      await page.waitForFunction(() => !document.querySelector('[data-hs-preset][aria-checked="true"]'));
      // The same model returns to a preset.
      await preset('auto').click();
      await page.waitForFunction(() => lead.st.model === 'model-0');
      assert.deepEqual(posts.at(-1).body, { preset: 'auto' });
      await page.waitForFunction(() => document.querySelector('[data-hs-preset="auto"]').getAttribute('aria-checked') === 'true');
      // An effort the model does not take is dropped.
      await page.locator('.lmenu-model-trig').click();
      await page.locator('[data-model-id="model-2"]').click();
      await page.waitForFunction(() => lead.st.model === 'model-2');
      assert.deepEqual(posts.at(-1).body, { harness: 'claude', model: 'model-2' });

      // A cross-harness preset stages, then confirms.
      const before = posts.length;
      await preset('brain').click();
      assert.equal(posts.length, before, 'staged, not sent');
      assert.match(await page.locator('.lmenu-hs-flow').textContent(), /claude → codex · brain → codex\.large/);
      await page.locator('[data-hs-submit]').click();
      await page.waitForFunction(() => lead.st.backend === 'codex');
      assert.deepEqual(posts.at(-1).body, { preset: 'brain' });
      // A concrete-model harness offers no default row.
      await page.locator('[data-hs-target="werk"]').click();
      await page.locator('.lmenu-model-trig').click();
      assert.equal(await page.locator('[data-model-id=""]').count(), 0);
      await top.keyboard.press('Escape'); await top.keyboard.press('Escape'); await top.keyboard.press('Escape');

      // Auto resolving to another harness than the live one: saved, pending.
      ctl.work = { configured: 'auto', harness: 'claude', model: 'model-0', effort: 'high', available: true };
      await page.evaluate(() => { lead.st = { ...lead.st, backend: 'codex', model: 'target-model', effort: 'high' }; leadDraw(); });
      if (!(await portal.isVisible())) await trigger.click();
      await page.evaluate(() => composerAdapter.load(() => {}));
      await page.waitForFunction(() => /still runs/.test(document.querySelector('[data-hs-status="1"]').textContent));
      assert.match(await statusLine.textContent(), /claude · model-0 · high/);
      await within(portal, 320, 640);
      await portal.screenshot({ path: path.join(out, 'companion-auto-other-' + theme + '.png') });
      assert.ok(reads.length >= 2, 'the readback reloads after a save');
      assert.deepEqual(errors, []); await top.close();

      // --- ordinary main composer ----------------------------------------
      const main = await browser.newPage({ viewport: { width: 1280, height: 800 } });
      const mainErrors = []; main.on('pageerror', e => { mainErrors.push(e.message); console.error('PAGE ERROR', e.message); });
      const mctl = { hold: null, status: 200, role: true, work: { ...AUTO } };
      const m = await mount(main, theme, false, mctl);
      await main.locator('#composer-harness').click();
      await main.locator('[data-hs-target="codex"]').waitFor();
      assert.equal(await main.locator('[data-hs-presets="1"]').isVisible(), false, 'ordinary sessions show no presets');
      await within(main.locator('#harness-popover'), 1280, 800);
      await main.locator('#harness-popover').screenshot({ path: path.join(out, 'main-' + theme + '.png') });
      await main.locator('[data-effort="low"]').click();
      await main.waitForFunction(() => lead.st.effort === 'low');
      await main.locator('[data-hs-target="codex"]').click();
      await main.locator('[data-hs-submit]').click();
      await main.waitForFunction(() => lead.st.backend === 'codex');
      assert.deepEqual(m.posts, [{ path: '/agents/sess1/settings', body: { effort: 'low' } }, { path: '/agents/sess1/harness', body: { harness: 'codex' } }]);
      assert.deepEqual(m.reads, [], 'no Companion readback outside the compact frame');
      assert.deepEqual(mainErrors, []); await main.close();
    }
    console.log('Companion choice Chromium contracts passed; captures in ' + out);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
