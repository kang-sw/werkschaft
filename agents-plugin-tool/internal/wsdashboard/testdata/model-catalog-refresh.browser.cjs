// The hosted composer owns supChoices, independently of Settings' combobox cache.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const { assetBundle, pillsMarkup, composerScripts } = require('./composer-meter-fixture.cjs');

const B = assetBundle();
const discovered = 'openrouter/vendor/model';
const bundled = 'openrouter/vendor/bundled';
const session = { id: 'sess1', lead: true, can_control: true, backend: 'claude', model: 'sonnet', effort: 'low', status: 'idle' };
function choices(...ids) {
  return { harnesses: [
    { harness: 'claude', available: true, harness_switch: true, models: [{ id: 'sonnet' }], efforts: ['low', 'high'] },
    { harness: 'pi-rpc', available: true, harness_switch: true, models: ids.map(id => ({ id, thinking: true })),
      efforts: ['off', 'low', 'medium', 'high', 'xhigh'] }
  ] };
}

// The classic picker fixture predates composerScripts. Load the same production
// fragments in that case, including leadChoices and its generation checks.
function classicComposer(prelude) {
  const asset = name => readAssetSource('wsdashboard', name);
  const leads = asset('dashboard-leads.js');
  const start = leads.indexOf('  var composerTrigger');
  const end = leads.indexOf('  if (typeof onSessionReset', start);
  assert.ok(start >= 0 && end > start, 'composer adapter missing');
  return [
    readAssetSource('wswhiteboard', 'layout-phase.js'),
    'var mode="live", root=document.documentElement, doc=document, rp={};',
    asset('dashboard-tracker-support.js'),
    asset('dashboard-lead-permissions.js'),
    asset('dashboard-harness-switch.js'),
    asset('dashboard-lead-hero.js'),
    asset('dashboard-harness-popover.js'),
    asset('dashboard-lead-menu.js'),
    prelude,
    leads.slice(start, end),
  ].join('\n');
}

const prelude = `
var rid="sess1", leadEpoch=0, seq=0, lastRead;
lead.st=${JSON.stringify(session)};
function $(id){return document.getElementById(id);}
function mk(tag,cls,text){var el=document.createElement(tag);if(cls)el.className=cls;if(text!=null)el.textContent=text;return el;}
function rpBtn(cls,text){var el=mk("button",cls,text);el.type="button";return el;}
function rpId(){return "field-"+(++seq);}
function luIcon(name){
  var svg=document.createElementNS("http://www.w3.org/2000/svg","svg");
  var use=document.createElementNS(svg.namespaceURI,"use");
  svg.setAttribute("class","i li");
  use.setAttribute("href","#l-"+name);
  svg.appendChild(use);
  return svg;
}
function gIcon(name){return luIcon(name==="chev"?"chevron-down":name);}
function leadGone(st){return st.status==="closed" || st.status==="handed_off";}
function leadDraw(){composerSync(lead.st);}
function toast(){}
function tkFetch(url,body,done){
  lastRead=fetch(url).then(async r=>done(r.status,await r.json()));
}
function railPost(url,body,done){
  fetch(url,{method:"POST",body:JSON.stringify(body)}).then(async r=>done(r.status,await r.json()));
}
`;

async function checkComposer(page) {
  applyDefaultTimeouts(page);
  const errors = [], pending = [];
  page.on('pageerror', err => { errors.push(err.message); console.error(err); });
  await page.route('**/*', route => {
    if (route.request().isNavigationRequest()) {
      return route.fulfill({ contentType: 'text/html', body: `<!doctype html>
        <html data-hosted data-theme="dark" data-can-edit-settings="1"><style>${B.css}
        .cfoot { position:fixed; bottom:12px; left:12px; right:12px }</style>
        <body>${B.sprite}<div class="cfoot">${pillsMarkup({ ...session, canEdit: true })}</div></body></html>` });
    }
    pending.push(route);
  });
  async function take(method, pathname) {
    await waitUntil(method + ' ' + pathname, () => pending.length || errors.length);
    assert.deepEqual(errors, []);
    const route = pending.shift();
    assert.equal(route.request().method(), method);
    assert.equal(new URL(route.request().url()).pathname, pathname);
    return route;
  }
  const getCatalog = () => take('GET', '/support/choices');
  await page.goto('http://composer.test/');
  await page.evaluate(en => { window.wsT = (k, ...a) => (en[k] || k).replace(/\{(\d+)\}/g, (_, i) => a[i]); }, B.en);
  if (B.pickerJs) await page.addScriptTag({ content: B.pickerJs });
  await page.addScriptTag({ content: (composerScripts || classicComposer)(prelude) });

  const trigger = page.locator('#composer-harness');
  const card = page.locator('#harness-popover');
  const reload = card.locator('[data-hs-refresh]');
  const error = card.locator('[data-hs-refresh-error]');
  const pi = card.locator('[data-hs-target="pi-rpc"]');
  const model = card.locator('.lmenu-model-trig');
  const newRow = page.locator(`[data-model-id="${discovered}"]`);
  async function startReload() {
    await reload.click();
    const post = await take('POST', '/support/choices/refresh');
    assert.deepEqual(post.request().postDataJSON(), {});
    assert.equal(await reload.isDisabled(), true);
    assert.equal(await reload.getAttribute('aria-busy'), 'true');
    assert.equal(await reload.getAttribute('aria-label'), B.en['js.lmenu.models.reload.loading']);
    assert.equal(await error.isVisible(), false);
    assert.equal(await reload.locator('svg').evaluate(el => getComputedStyle(el).animationName), 'ws-step-rot');
    return post;
  }
  async function checkFailure() {
    await error.waitFor();
    assert.equal(await error.innerText(), B.en['js.lmenu.models.reload.error']);
    assert.equal(await reload.isEnabled(), true);
    assert.equal(await reload.getAttribute('aria-busy'), 'false');
    assert.equal(await pi.getAttribute('aria-checked'), 'true');
  }

  await trigger.click();
  await (await getCatalog()).fulfill({ json: choices(bundled) });
  await pi.click();

  const failure = { status: 503, json: { error: 'unavailable' } };
  await (await startReload()).fulfill(failure);
  await checkFailure();
  await (await startReload()).fulfill({ json: { ok: true } });
  await (await getCatalog()).fulfill(failure);
  await checkFailure();

  // Reopening renders held choices immediately. Let this older background
  // GET finish only after a manual reload has published the new catalog.
  await trigger.click();
  await trigger.click();
  const stale = await getCatalog();
  await page.evaluate(() => { window.staleRead = lastRead; });
  await pi.click();
  await (await startReload()).fulfill({ json: { ok: true } });
  const fresh = await getCatalog();
  assert.equal(await reload.isDisabled(), true, 'POST acknowledgement alone cannot finish the reload');
  await model.click();
  await page.locator(`[data-model-id="${bundled}"]`).waitFor();
  assert.equal(await newRow.count(), 0);
  await fresh.fulfill({ json: choices(bundled, discovered) });
  await card.locator('[data-hs-refresh][aria-busy="false"]').waitFor();
  assert.equal(await reload.isEnabled(), true);
  assert.equal(await error.isVisible(), false);
  assert.equal(await pi.getAttribute('aria-checked'), 'true');
  await newRow.waitFor();
  await stale.fulfill({ json: choices(bundled) });
  await page.evaluate(() => window.staleRead);
  assert.deepEqual(await page.evaluate(() => supHarness('pi-rpc').models.map(m => m.id)), [bundled, discovered]);
  assert.equal(await newRow.isVisible(), true);
  if (process.argv[2]) await page.screenshot({ path: path.join(process.argv[2], 'model-catalog-refresh.png') });

  // Cross-path: disabling pi-rpc through ws-account-changed mid manual reload
  // clears the staged target; the superseded reload response and the fresh
  // disabled answer must not resurrect pi-rpc, and re-enabling restores it.
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => !document.querySelector('.ws-model-pop'));
  const crossReload = await startReload();
  await crossReload.fulfill({ json: { ok: true } });
  const reloaded = await getCatalog();
  await page.evaluate(() => { window.crossReloadRead = lastRead; });
  await page.evaluate(() => {
    document.dispatchEvent(new CustomEvent('ws-account-changed', { detail: { disabled_harnesses: ['pi-rpc'] } }));
  });
  const disabledReload = await getCatalog();
  await page.evaluate(() => { window.crossDisabledRead = lastRead; });
  assert.equal(await reload.isEnabled(), true, 'account change releases the superseded reload button');
  assert.equal(await page.evaluate(() => wsDisabledHarness('pi-rpc')), true);
  await disabledReload.fulfill({
    json: {
      harnesses: choices(bundled, discovered).harnesses.filter(h => h.harness !== 'pi-rpc'),
      disabled_harnesses: ['pi-rpc'],
    },
  });
  await page.evaluate(() => window.crossDisabledRead);
  await pi.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => supHarness('pi-rpc')), null);
  await reloaded.fulfill({ json: { ...choices(bundled, discovered), disabled_harnesses: [] } });
  await page.evaluate(() => window.crossReloadRead);
  assert.equal(await pi.count(), 0, 'stale reload completion cannot resurrect disabled pi-rpc');
  assert.equal(await page.evaluate(() => wsDisabledHarness('pi-rpc')), true);
  assert.equal(await page.evaluate(() => supHarness('pi-rpc')), null);
  assert.equal(await reload.isEnabled(), true);
  assert.equal(await error.isVisible(), false);

  await page.evaluate(() => {
    document.dispatchEvent(new CustomEvent('ws-account-changed', { detail: { disabled_harnesses: [] } }));
  });
  const enabledReload = await getCatalog();
  await page.evaluate(() => { window.crossEnabledRead = lastRead; });
  await enabledReload.fulfill({ json: { ...choices(bundled, discovered), disabled_harnesses: [] } });
  await page.evaluate(() => window.crossEnabledRead);
  await pi.waitFor();
  assert.equal(await page.evaluate(() => wsDisabledHarness('pi-rpc')), false);
  await pi.click();
  assert.equal(await pi.getAttribute('aria-checked'), 'true', 're-enable restores pi-rpc selection');
  await model.click();
  await newRow.waitFor();

  await newRow.click();
  await card.locator('[data-effort-stop="high"]').click();
  assert.equal(await page.evaluate(() => lead.st.backend), 'claude');
  assert.equal(pending.length, 0, 'selection stays staged until submit');
  await card.locator('[data-hs-submit]').click();
  const change = await take('POST', '/agents/sess1/harness');
  // Pi encodes the provider in the model ID itself.
  assert.deepEqual(change.request().postDataJSON(), { harness: 'pi-rpc', model: discovered, effort: 'high' });
  await change.fulfill({ json: { ...session, backend: 'pi-rpc', model: discovered, effort: 'high' } });
  await page.waitForFunction(() => lead.st.backend === 'pi-rpc');
  assert.deepEqual(errors, []);
}

(async () => {
  const browser = await chromium.launch();
  try {
    await checkComposer(await browser.newPage({ reducedMotion: 'no-preference' }));
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
