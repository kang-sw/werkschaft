const { interruptPost } = require('./hold-gestures.cjs');
const assert = require('node:assert/strict');
const { popup, option, openModel, closedModel } = require('./model-picker-browser-helpers.cjs');

module.exports = async function lifecycle(ctx) {
  const { page, cfg, input, result, open, query, miniFrame, control, switchLead, expected } = ctx;
  const state = async rid => {
    const response = await page.request.get(`${cfg.base}/s/${rid}/mini-chat`);
    assert.equal(response.status(), 200);
    return response.json();
  };
  const pick = async harness => {
    await page.locator('.cq .cc-harness').click();
    await page.locator('.cq-hpick:not([hidden])').waitFor();
    const composer = await page.locator('.cq-top').boundingBox();
    const picker = await page.locator('.cq-hpick').boundingBox();
    assert(picker.y >= composer.y + composer.height, 'picker opens downward');
    await page.locator('.cq-hpick-opt').filter({ has: page.locator('.cq-hpick-name', { hasText: new RegExp(`^${harness}$`) }) }).click();
  };
  // Observe native sockets without replacing their transport or responses.
  // The daemon restart below reloads all documents with this observer installed.
  await page.addInitScript(() => {
    const NativeSocket = window.WebSocket;
    const records = [];
    window.__commandModalSockets = records;
    window.WebSocket = new Proxy(NativeSocket, {
      construct(Target, args) {
        const socket = Reflect.construct(Target, args);
        const record = { socket, url: String(args[0]), opened: false, closed: false };
        records.push(record);
        socket.addEventListener('open', () => { record.opened = true; });
        socket.addEventListener('close', () => { record.closed = true; });
        return socket;
      },
    });
  });
  // The daemon fixture advertises harness names. Enrich just the first
  // response with string IDs so the next real Apply drops the catalog.
  const harnessURL = cfg.base + '/s/' + cfg.leadA + '/mini-chat/harness';
  const chosen = 'codex-large';
  await page.route(harnessURL, async route => {
    const response = await route.fetch();
    const json = await response.json();
    json.available_harnesses = json.available_harnesses.map(h => h === 'codex'
      ? { harness: h, models: ['codex-small', chosen], efforts: ['low', 'high'] } : h);
    await route.fulfill({ response, json });
  }, { times: 1 });
  await pick('codex');
  await page.locator('.cq-hpick').waitFor({ state: 'hidden' });
  assert.equal((await state(cfg.leadA)).explicit.harness, 'codex');
  assert.equal((await state(cfg.leadA)).mini_reply_id, cfg.miniA);

  const model = page.locator('button.cq-hpick-sel');
  const effort = page.locator('select.cq-hpick-sel');
  await page.locator('.cq .cc-harness').click();
  const search = await openModel(page, model);
  const row = option(page, chosen);
  assert.equal(await row.locator('.ws-model-primary').textContent(), chosen);
  assert.equal(await row.locator('.ws-model-badge').count(), 0, 'no inferred model capabilities');
  assert.equal(await option(page, 'codex-small').getAttribute('aria-selected'), 'true');
  if (cfg.visualDir) {
    await page.screenshot({ path: require('node:path').join(cfg.visualDir, 'command.png'), animations: 'disabled' });
  }
  await search.press('End');
  assert.equal(await search.getAttribute('aria-activedescendant'), await row.getAttribute('id'));
  await page.keyboard.press('Escape');
  await closedModel(page, model);
  assert.equal(await model.evaluate(el => el.value), 'codex-small');
  assert(await page.locator('.cq-hpick').isVisible(), 'Escape keeps the harness picker open');
  await model.press('l');
  await search.waitFor();
  assert.equal(await search.inputValue(), 'l', 'typing on the trigger seeds search');
  await search.fill('');
  await search.press('Home');
  assert.equal(await search.getAttribute('aria-activedescendant'), await option(page, 'codex-small').getAttribute('id'));
  await search.press('ArrowDown');
  assert.equal(await search.getAttribute('aria-activedescendant'), await row.getAttribute('id'));
  await search.press('Enter');
  await closedModel(page, model);
  assert.equal(await model.textContent(), chosen);
  await effort.selectOption('high');
  const apply = async () => {
    const [req] = await Promise.all([
      page.waitForRequest(r => r.url() === harnessURL && r.method() === 'POST'),
      page.locator('.cq-hpick-apply').click(),
    ]);
    assert.deepEqual(req.postDataJSON(), { harness: 'codex', provider: '', model: chosen, effort: 'high' });
    await page.locator('.cq-hpick').waitFor({ state: 'hidden' });
    const saved = await state(cfg.leadA);
    assert.equal(saved.explicit.model, chosen);
    assert.equal(saved.explicit.effort, 'high');
  };
  await apply();
  await page.locator('.cq .cc-harness').click();
  assert.equal(await effort.count(), 0, 'names-only response has no effort catalog');
  assert.equal(await model.evaluate(el => el.value), chosen);
  await openModel(page, model);
  assert.equal(await popup(page).getByRole('option').count(), 1);
  assert.equal(await row.getAttribute('aria-selected'), 'true', 'held ID survives an empty catalog');
  await page.keyboard.press('Escape');
  await closedModel(page, model);
  await apply();
  console.log('PASS command model keyboard selection and held model/effort Apply without catalog');
  await switchLead(cfg.leadB);
  assert.equal(await page.locator('.cq-frame-host iframe').count(), 1);
  let frame = await miniFrame();
  await frame.getByText('Other mini private reply.', { exact: false }).first().waitFor();
  assert.equal(await frame.getByText('mini-private-phrase', { exact: false }).count(), 0);
  await pick('claude');
  await page.locator('.cq-hpick').waitFor({ state: 'hidden' });
  assert.equal((await state(cfg.leadB)).explicit.harness, 'claude');
  await switchLead(cfg.leadA);
  assert.equal((await state(cfg.leadA)).explicit.harness, 'codex');
  await page.goto('about:blank');
  await control('restart');
  await page.goto(`${cfg.base}/s/${cfg.leadA}`);
  await page.waitForFunction(() => !!window.WsCommandModal);
  await open();
  for (const [lead, mini, harness, privateText] of [
    [cfg.leadA, cfg.miniA, 'codex', 'mini-private-phrase'],
    [cfg.leadB, cfg.miniB, 'claude', 'Other mini private reply.'],
  ]) {
    const st = await state(lead);
    assert.equal(st.mini_reply_id, mini, 'restart reuses same mini rid');
    assert.equal(st.explicit.harness, harness, 'restart recovers explicit selection');
    // This is the real owner-authorized ConvHistory adapter; direct ordinary
    // transcript reads of the private mini are deliberately refused.
    const response = await page.request.get(`${cfg.base}/s/${lead}/mini-chat/history`);
    assert.equal(response.status(), 200);
    const history = await response.json();
    assert.equal(history.mini_reply_id, mini);
    assert(history.messages.length > 0, 'restart recovers transcript');
    const serialized = JSON.stringify(history.messages);
    assert(serialized.includes(privateText), 'restart recovers private reply');
    assert(serialized.includes('ws.fs.read'), 'restart recovers tool turn');
    assert(serialized.includes('<ws:view>'), 'restart recovers view source');
  }
  frame = await miniFrame();
  await frame.locator('#r-entries .turnline:not([hidden])').first().waitFor();
  await frame.locator('#r-entries iframe.doc-frame').first().waitFor();

  // Exercise all three real owners together: the mini document opens a broker
  // overlay while the actual harness picker remains open behind it.
  await page.locator('.cq .cc-harness').click();
  await page.locator('.cq-hpick:not([hidden])').waitFor();
  const viewHandle = await frame.locator('#r-entries iframe.doc-frame').first().elementHandle();
  const view = await viewHandle.contentFrame();
  assert(view, 'restored view has a sandbox document');
  await view.locator('[data-cam="zoom"]').first().click();
  await page.locator('.wsv-fullscreen').waitFor();
  assert.equal(await frame.locator('.wsv-fullscreen').count(), 0, 'mini overlay breaks out to top viewport');
  assert(await page.locator('.cq-hpick').isVisible(), 'picker remains open beneath broker overlay');
  await page.keyboard.press('Escape');
  await page.locator('.wsv-fullscreen').waitFor({ state: 'detached' });
  assert(await page.locator('.cq-hpick').isVisible(), 'first Escape closes overlay only');
  assert(await page.locator('.cq-modal').isVisible());
  await view.waitForFunction(() => document.activeElement?.matches('[data-cam="zoom"]'));
  // Focus restored inside the nested mini document relays this key to the host.
  await page.keyboard.press('Escape');
  await page.locator('.cq-hpick').waitFor({ state: 'hidden' });
  assert(await page.locator('.cq-modal').isVisible(), 'second Escape closes picker only');
  await input.press('Escape');
  await page.waitForFunction(() => !window.WsCommandModal.isOpen());
  await open();
  console.log('PASS real mini broker overlay -> picker -> modal Escape chain');

  // Drop exactly one native WebSocket and let the production stream reconnect.
  frame = await miniFrame();
  const socketPath = `/s/${cfg.miniA}/events`;
  await frame.waitForFunction(path => window.__commandModalSockets.some(r => r.url.includes(path) && r.socket.readyState === WebSocket.OPEN), socketPath);
  const before = await frame.evaluate(path => {
    const records = window.__commandModalSockets.filter(r => r.url.includes(path));
    return { total: records.length, active: records.filter(r => r.socket.readyState === WebSocket.OPEN).length };
  }, socketPath);
  const turnKeys = await frame.locator('#r-entries .turnline').evaluateAll(nodes => nodes.map(node => node.closest("[data-entry]").dataset.entry));
  assert.equal(before.active, 1);
  await page.evaluate(rid => {
    window.__commandModalStates = [];
    window.addEventListener('message', event => {
      if (event.data?.wsMiniFrame === 'state' && event.data.rid === rid) {
        window.__commandModalStates.push(event.data);
      }
    });
  }, cfg.miniA);
  const dropped = await frame.evaluate(path => {
    const active = window.__commandModalSockets.filter(r => r.url.includes(path) && r.socket.readyState === WebSocket.OPEN);
    active.forEach(r => r.socket.close(4000, 'command-modal-reconnect-test'));
    return active.length;
  }, socketPath);
  assert.equal(dropped, 1);
  await page.waitForFunction(() => window.__commandModalStates.some(s => !s.connected && s.reconnecting));
  await frame.waitForFunction(({ path, total }) => {
    const records = window.__commandModalSockets.filter(r => r.url.includes(path));
    return records.length > total && records.filter(r => r.socket.readyState === WebSocket.OPEN).length === 1;
  }, { path: socketPath, total: before.total });
  await page.waitForFunction(() => window.__commandModalStates.some(s => s.connected && !s.reconnecting));
  await frame.locator('#r-entries .turnline:not([hidden])').first().waitFor();
  await frame.locator('#r-entries iframe.doc-frame').first().waitFor();
  await frame.getByText('mini-private-phrase', { exact: false }).first().waitFor();
  const turns = await frame.locator('#r-entries .turnline').count();
  assert.deepEqual(await frame.locator('#r-entries .turnline').evaluateAll(nodes => nodes.map(node => node.closest("[data-entry]").dataset.entry)), turnKeys, 'reconnect preserves existing turn identities exactly once');
  const views = await frame.locator('#r-entries iframe.doc-frame').count();
  await input.fill('Reconnect lookup');
  await input.press('Enter');
  await control('stream', { rid: cfg.miniA, text: 'Reconnect streaming marker' });
  await page.locator('.cq .ccomp[data-running="true"] .cc-stop').waitFor();
  await frame.locator('#r-convlive').filter({ hasText: 'Reconnect streaming marker' }).waitFor();
  await control('settle', { rid: cfg.miniA, text: 'Reconnect settled marker' });
  await frame.locator('#r-entries').filter({ hasText: 'Reconnect settled marker' }).waitFor();
  assert.equal(await frame.locator('#r-entries .turnline').count(), turns + 1, 'one submitted turn appends exactly one turn');
  const settledKeys = await frame.locator('#r-entries .turnline').evaluateAll(nodes => nodes.map(node => node.closest("[data-entry]").dataset.entry));
  for (const key of turnKeys) assert.equal(settledKeys.filter(value => value === key).length, 1, 'existing turn remains unique after continuation');
  assert.equal(await frame.locator('#r-entries iframe.doc-frame').count(), views, 'reconnect preserves view without duplication');
  assert.equal(await frame.locator('#r-entries .bub').filter({ hasText: 'Reconnect settled marker' }).count(), 1, 'settled reply appears once in the conversation body');
  console.log('PASS native WebSocket reconnect restores tools/views and continues streaming exactly once');

  expected.set(`503 /s/${cfg.leadA}/mini-chat/harness`, 1);
  await pick('missing');
  await page.locator('.cq-hpick [role="alert"]').waitFor();
  assert.equal((await state(cfg.leadA)).explicit.harness, 'codex', 'unavailable selection preserves valid choice');
  await input.press('Escape');
  assert(await page.locator('.cq-modal').isVisible());
  console.log('PASS two-lead isolation, real daemon restart/history/harness persistence, structured unavailable picker');

  await page.locator('.cq-digest-trigger').click();
  await page.locator('.cq-digest-input').fill('Explicit owner digest');
  await control('digest-error', { on: '1' });
  expected.set(`502 /s/${cfg.leadA}/mini-chat/digest`, 1);
  await page.locator('.cq-digest-acts .cq-btn-primary').click();
  await page.locator('.cq-digest-card .cq-digest-err').waitFor();
  assert.equal(await page.locator('.cq-confirm-card').count(), 0, 'delivery failure never confirms');
  await control('digest-error', { on: '0' });
  await page.locator('.cq-digest-acts .cq-btn-primary').click();
  await page.locator('.cq-confirm-card').waitFor();
  assert.equal((await (await control('mail-count')).json()).count, 1);
  await input.fill('running stop acceptance');
  await input.press('Enter');
  await control('stream', { rid: cfg.miniA, text: 'Stop acceptance running marker' });
  await page.locator('.cq .ccomp[data-running="true"] .cc-stop').waitFor();
  await interruptPost(page, '.cq .cc-stop', `/s/${cfg.leadA}/mini-chat/stop`, { name: 'compact', key: 'Space' });
  await page.waitForFunction(() => document.querySelector('.cq .ccomp')?.dataset.running !== 'true');
  assert.equal((await state(cfg.leadA)).running, false);
  console.log('PASS explicit digest error/success confirmation and Stop cancellation');

  // Lead-switch digest isolation: opening lead A's preview must never leak A's
  // private assistant reply into lead B's preview or outgoing digest payload.
  await page.locator('.cq-digest-trigger').click();
  await page.waitForFunction(() => (document.querySelector('.cq-digest-input')?.value || '').trim().length > 0);
  const leadADigestPreview = await page.locator('.cq-digest-input').inputValue();
  assert(
    leadADigestPreview.includes('Stop acceptance running marker') || leadADigestPreview.includes('Reconnect settled marker'),
    `lead A digest loads lead A reply: ${leadADigestPreview}`,
  );
  assert(!leadADigestPreview.includes('Other mini private reply.'), 'lead A digest excludes lead B reply');
  await switchLead(cfg.leadB);
  await page.locator('.cq-digest-trigger').click();
  await page.waitForFunction(() => (document.querySelector('.cq-digest-input')?.value || '').includes('Other mini private reply.'));
  const leadBDigestPreview = await page.locator('.cq-digest-input').inputValue();
  assert(leadBDigestPreview.includes('Other mini private reply.'), 'lead B digest loads lead B reply');
  assert(!leadBDigestPreview.includes(leadADigestPreview), 'lead B digest never retains lead A draft');
  assert(!leadBDigestPreview.includes('Stop acceptance running marker'), 'lead B digest excludes lead A stopped reply');
  assert(!leadBDigestPreview.includes('Reconnect settled marker'), 'lead B digest excludes lead A settled reply');
  assert(!leadBDigestPreview.includes('mini-private-phrase'), 'lead B digest excludes lead A private text');
  assert(!leadBDigestPreview.includes('Explicit owner digest'), 'lead B digest excludes lead A prior draft');
  const [leadBDigestReq] = await Promise.all([
    page.waitForRequest(req => req.method() === 'POST' && new URL(req.url()).pathname === `/s/${cfg.leadB}/mini-chat/digest`),
    page.locator('.cq-digest-acts .cq-btn-primary').click(),
  ]);
  await page.locator('.cq-confirm-card').waitFor();
  const leadBDigestPayload = JSON.parse(leadBDigestReq.postData() || '{}');
  assert(String(leadBDigestPayload.content || '').includes('Other mini private reply.'), 'lead B outgoing digest sends lead B reply');
  assert(!String(leadBDigestPayload.content || '').includes(leadADigestPreview), 'lead B outgoing digest never leaks lead A reply');
  assert(!String(leadBDigestPayload.content || '').includes('mini-private-phrase'), 'lead B outgoing digest never leaks lead A private text');
  await switchLead(cfg.leadA);
  console.log('PASS lead-switch digest preview & outgoing payload isolation');

  // Chat send/ensure rejection & transport failures surface errors and preserve
  // the user's draft without false accepted turns or clobbering newer typing.
  // The restored frame must include the last accepted turn before counting.
  await (await miniFrame()).locator('#r-entries .turnline').nth(settledKeys.length).waitFor({ state: 'attached' });
  const turnsBeforeReject = await (await miniFrame()).locator('#r-entries .turnline').count();
  const sendRoute = url => url.pathname === `/s/${cfg.leadA}/mini-chat/send`;
  const readDraft = () => page.evaluate(rid => localStorage.getItem(`ws.command_modal.draft.${rid}`) || '', cfg.leadA);

  expected.set(`400 /s/${cfg.leadA}/mini-chat/send`, 1);
  await page.route(sendRoute, route => route.fulfill({
    status: 400,
    json: { error: 'mini admission rejected', code: 'mini_request_failed', message: 'mini admission rejected' },
  }), { times: 1 });
  await input.fill('Recoverable rejected prompt');
  await input.press('Enter');
  await page.locator('.cq-banner-err[role="alert"] .cq-banner-msg').filter({ hasText: 'mini admission rejected' }).waitFor();
  assert.equal(await page.locator('.cq .cc-input').inputValue(), 'Recoverable rejected prompt', 'HTTP 400 restores prompt');
  assert.equal(await readDraft(), 'Recoverable rejected prompt', 'HTTP 400 preserves persisted draft');
  assert.equal(await page.locator('.cq .ccomp[data-running="true"]').count(), 0, 'HTTP 400 never shows false running turn');
  assert.equal(await (await miniFrame()).locator('#r-entries .turnline').count(), turnsBeforeReject, 'HTTP 400 adds zero transcript turns');

  expected.set(`FAIL /s/${cfg.leadA}/mini-chat/send`, 1);
  await page.route(sendRoute, route => route.abort('failed'), { times: 1 });
  await input.fill('Recoverable transport prompt');
  await input.press('Enter');
  await page.locator('.cq-banner-err[role="alert"] .cq-banner-msg').waitFor();
  assert((await page.locator('.cq-banner-err[role="alert"] .cq-banner-msg').textContent() || '').trim().length > 0, 'transport error renders visible alert');
  assert.equal(await page.locator('.cq .cc-input').inputValue(), 'Recoverable transport prompt', 'transport error restores prompt');
  assert.equal(await readDraft(), 'Recoverable transport prompt', 'transport error preserves persisted draft');
  assert.equal(await page.locator('.cq .ccomp[data-running="true"]').count(), 0, 'transport error never shows false running turn');
  assert.equal(await (await miniFrame()).locator('#r-entries .turnline').count(), turnsBeforeReject, 'transport error adds zero transcript turns');

  let releaseLateReject, markLateStarted;
  const lateRejectGate = new Promise(resolve => { releaseLateReject = resolve; });
  const lateRejectStarted = new Promise(resolve => { markLateStarted = resolve; });
  expected.set(`400 /s/${cfg.leadA}/mini-chat/send`, 1);
  await page.route(sendRoute, async route => {
    markLateStarted();
    await lateRejectGate;
    await route.fulfill({
      status: 400,
      json: { error: 'late send rejection', code: 'mini_request_failed', message: 'late send rejection' },
    });
  }, { times: 1 });
  await input.fill('Prompt before newer typing');
  await input.press('Enter');
  await lateRejectStarted;
  await input.fill('Newer user typing');
  releaseLateReject();
  await page.locator('.cq-banner-err[role="alert"] .cq-banner-msg').filter({ hasText: 'late send rejection' }).waitFor();
  assert.equal(await page.locator('.cq .cc-input').inputValue(), 'Newer user typing', 'failed send does not overwrite newer typing');
  await page.waitForFunction(lead => localStorage.getItem('ws.command_modal.draft.' + lead) === 'Newer user typing', cfg.leadA);
  assert.equal(await readDraft(), 'Newer user typing', 'failed send preserves newer typing draft');
  await page.locator('.cq-banner-err .cq-confirm-x').click();
  await page.locator('.cq-banner-slot').waitFor({ state: 'hidden' });
  await input.fill('');

  const ensureStateRoute = url => url.pathname === `/s/${cfg.leadA}/mini-chat`;
  const ensureRoute = url => url.pathname === `/s/${cfg.leadA}/mini-chat/ensure`;
  await page.evaluate(() => window.WsCommandModal.close());
  await page.route(ensureStateRoute, route => route.fulfill({
    status: 200,
    json: { lead_reply_id: cfg.leadA, mini_reply_id: '', iframe_url: '', active: false, running: false, available_harnesses: ['claude', 'codex'] },
  }), { times: 1 });
  expected.set(`503 /s/${cfg.leadA}/mini-chat/ensure`, 1);
  await page.route(ensureRoute, route => route.fulfill({
    status: 503,
    json: { unavailable: { code: 'mini_harness_unavailable', harness: 'missing', message: 'Ensure failed keeps draft' } },
  }), { times: 1 });
  await open();
  await page.locator('.cq-welcome').waitFor({ state: 'visible' });
  await input.fill('Recoverable ensure prompt');
  await input.press('Enter');
  await page.locator('.cq-banner-warn[role="alert"] .cq-banner-msg').filter({ hasText: 'Ensure failed keeps draft' }).waitFor();
  assert.equal(await page.locator('.cq .cc-input').inputValue(), 'Recoverable ensure prompt', 'ensure failure restores prompt');
  assert.equal(await readDraft(), 'Recoverable ensure prompt', 'ensure failure preserves persisted draft');
  await page.evaluate(() => window.WsCommandModal.close());
  await open();
  await miniFrame();
  console.log('PASS rejected chat send (HTTP 400 + transport + newer-typing + ensure failure) error alerts and draft recovery');

  // Stale initial GET must not destroy new mini frame or Stop state after ensure/send.
  // First apply empty state via a completed GET so miniState.mini_reply_id is empty,
  // ensuring submitChatPrompt takes the ensure -> send path while reopened GET is held.
  await page.evaluate(() => window.WsCommandModal.close());
  await page.route(ensureStateRoute, route => route.fulfill({
    status: 200,
    json: { lead_reply_id: cfg.leadA, mini_reply_id: '', iframe_url: '', active: false, running: false, available_harnesses: ['claude', 'codex'] },
  }), { times: 1 });
  await open();
  await page.locator('.cq-welcome').waitFor({ state: 'visible' });
  assert.equal(await page.locator('.cq-frame-host > iframe').count(), 0, 'empty state unmounts mini frame');
  await page.evaluate(() => window.WsCommandModal.close());

  let releaseStaleGet, markStaleGetStarted, markStaleGetDone;
  const staleGetGate = new Promise(resolve => { releaseStaleGet = resolve; });
  const staleGetStarted = new Promise(resolve => { markStaleGetStarted = resolve; });
  const staleGetDone = new Promise(resolve => { markStaleGetDone = resolve; });
  await page.route(ensureStateRoute, async route => {
    try {
      markStaleGetStarted();
      await staleGetGate;
      await route.fulfill({
        status: 200,
        json: { lead_reply_id: cfg.leadA, mini_reply_id: '', iframe_url: '', active: false, running: false, available_harnesses: ['claude', 'codex'] },
      });
    } finally {
      markStaleGetDone();
    }
  }, { times: 1 });
  await open();
  await staleGetStarted;
  const ensureReqPromise = page.waitForRequest(req => req.method() === 'POST' && new URL(req.url()).pathname === `/s/${cfg.leadA}/mini-chat/ensure`);
  await input.fill('Stale GET race prompt');
  await input.press('Enter');
  await ensureReqPromise;
  await page.locator('.cq-frame-host > iframe').waitFor({ state: 'attached' });
  await page.locator('.cq .ccomp[data-running="true"] .cc-stop').waitFor();
  releaseStaleGet();
  await staleGetDone;
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await page.locator('.cq-frame-host > iframe').count(), 1, 'stale initial GET preserves new mini frame');
  assert.equal(await page.locator('.cq-frame-host').evaluate(el => el.hidden), false, 'stale initial GET keeps frame host visible');
  assert.equal(await page.locator('.cq .ccomp').getAttribute('data-running'), 'true', 'stale initial GET preserves Stop state');
  await interruptPost(page, '.cq .cc-stop', `/s/${cfg.leadA}/mini-chat/stop`);
  await page.waitForFunction(() => document.querySelector('.cq .ccomp')?.dataset.running !== 'true');
  assert.equal((await state(cfg.leadA)).running, false);
  console.log('PASS stale initial GET invalidated across ensure/send');

  // Delay only delivery of a real adapter response. Release and join each
  // handler after the newer result renders, so stale writes are observable.
  async function holdSearch(text) {
    let release, entered, finished;
    const gate = new Promise(resolve => { release = resolve; });
    const started = new Promise(resolve => { entered = resolve; });
    const done = new Promise(resolve => { finished = resolve; });
    const match = url => url.pathname === '/api/conv/search' && url.searchParams.get('q') === text;
    const handler = async route => {
      try {
        const response = await route.fetch();
        entered();
        await gate;
        await route.fulfill({ response }).catch(() => {});
      } finally {
        finished();
      }
    };
    await page.route(match, handler, { times: 1 });
    return {
      started,
      async release() {
        release();
        await done;
        await page.unroute(match, handler);
        await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      },
    };
  }
  const prefixGate = await holdSearch('needle');
  await query('# needle');
  await prefixGate.started;
  await result.locator('.cq-empty').waitFor();
  await query('@ Alpha', 'Alpha');
  const prefixResult = await result.textContent();
  await prefixGate.release();
  assert.equal(await result.textContent(), prefixResult, 'older prefix response cannot replace board results');

  const newerGate = await holdSearch('needle');
  await query('# needle');
  await newerGate.started;
  await query('# cross-session-needle', 'cross-session-needle');
  const newerResult = await result.textContent();
  await newerGate.release();
  assert.equal(await result.textContent(), newerResult, 'older same-prefix response cannot replace newer query');

  const leadGate = await holdSearch('current-session');
  await query('# current-session');
  await leadGate.started;
  await switchLead(cfg.leadB);
  await query('# cross-session-needle', 'cross-session-needle');
  const otherLeadResult = await result.textContent();
  await leadGate.release();
  assert.equal(await result.textContent(), otherLeadResult, 'old lead response cannot replace current lead results');
  assert.equal(await page.evaluate(() => window.WsCommandModal.activeLeadRid()), cfg.leadB);
  await switchLead(cfg.leadA);
  await query('#');
  await result.locator('.cq-empty').waitFor();
  await query('@ zzzznoresult');
  await result.locator('.cq-empty').waitFor();
  console.log('PASS loading/empty/no-results and stale prefix, newer query, and lead-switch cancellation');

  // Explicit error injections model an older daemon and a configured but
  // unavailable harness. Search keeps using real routes in both states.
  const stateRoute = url => url.pathname === `/s/${cfg.leadA}/mini-chat`;
  for (const status of [404, 503]) {
    await page.evaluate(() => window.WsCommandModal.close());
    expected.set(`${status} /s/${cfg.leadA}/mini-chat`, 1);
    await page.route(stateRoute, route => route.fulfill({
      status,
      json: status === 404
        ? { code: 'mini_route_not_found', message: 'Older daemon route unavailable' }
        : { unavailable: { code: 'mini_harness_unavailable', harness: 'missing', message: 'Controlled state unavailable' } },
    }), { times: 1 });
    await open();
    if (status === 404) {
      await page.waitForFunction(() => document.querySelector('.cq .cc-send')?.disabled === true);
      assert(await page.locator('.cq-welcome').isVisible(), '404 shows compatible search-only welcome');
    } else {
      await page.locator('.cq-banner-msg').filter({ hasText: 'Controlled state unavailable' }).waitFor();
    }
    await query('?', '?');
    assert.equal(await result.locator('.cq-row').count(), 8, 'all search modes remain available');
    await query('@ Alpha', 'Alpha');
    await page.unroute(stateRoute);
    await page.evaluate(() => window.WsCommandModal.close());
    await open();
    // Fresh framed loads render the newest frameEntryFirst (12) rows first;
    // assert the latest persisted reply bubble is visible on recovery.
    await (await miniFrame()).locator('#r-entries .bub').filter({ hasText: 'Reconnect settled marker' }).first().waitFor();
    assert.equal((await state(cfg.leadA)).explicit.harness, 'codex', 'state errors preserve persisted harness');
  }
  console.log('PASS explicit 404/503 mini state compatibility with real search and recovery');

  // Exact focus restoration and repeated keyboard traversal stay in the modal.
  await page.evaluate(() => window.WsCommandModal.close());
  await page.evaluate(() => {
    const button = document.createElement('button');
    button.id = 'command-modal-focus-trigger';
    button.textContent = 'Command focus trigger';
    Object.assign(button.style, { position: 'fixed', top: '0', right: '0' });
    document.body.append(button);
    button.focus();
  });
  for (const chord of ['Control+Space', 'Control+k', 'Meta+k', '/']) {
    await page.locator('#command-modal-focus-trigger').focus();
    await page.keyboard.press(chord);
    await page.locator('.cq-modal').waitFor({ state: 'visible' });
    await input.fill('');
    assert(await page.locator('.cq-chat-stage').isVisible(), `${chord} opens default chat`);
    for (const direction of ['Tab', 'Shift+Tab']) {
      for (let i = 0; i < 30; i++) {
        await page.keyboard.press(direction);
        assert(await page.evaluate(() => !!document.activeElement?.closest('.cq-modal')), `${direction} focus contained`);
      }
    }
    await input.press('Escape');
    await page.waitForFunction(() => document.activeElement?.id === 'command-modal-focus-trigger');
  }
  for (const tag of ['input', 'textarea', 'div']) {
    await page.evaluate(tag => {
      const element = document.createElement(tag);
      element.id = 'literal-slash-input';
      if (tag === 'div') element.contentEditable = 'true';
      Object.assign(element.style, { position: 'fixed', top: '0', right: '0' });
      document.body.append(element);
      element.focus();
    }, tag);
    await page.keyboard.type('/');
    assert.equal(await page.evaluate(() => window.WsCommandModal.isOpen()), false);
    assert.equal(await page.locator('#literal-slash-input').evaluate(node => node.value ?? node.textContent), '/');
    await page.locator('#literal-slash-input').evaluate(node => node.remove());
  }
  for (const cls of ['xterm', 'tm-host']) {
    await page.evaluate(cls => {
      const element = document.createElement('textarea');
      element.className = cls;
      element.id = 'terminal-pass';
      document.body.append(element);
      element.focus();
    }, cls);
    for (const chord of ['Control+Space', 'Control+k', '/']) await page.keyboard.press(chord);
    assert.equal(await page.evaluate(() => window.WsCommandModal.isOpen()), false, `${cls} pass-through`);
    await page.locator('#terminal-pass').evaluate(node => node.remove());
  }
  await page.evaluate(() => {
    for (const init of [{ key: ' ', metaKey: true }, { key: 'k', ctrlKey: true, isComposing: true }, { key: '/', isComposing: true }]) {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init }));
    }
  });
  assert.equal(await page.evaluate(() => window.WsCommandModal.isOpen()), false, 'Cmd+Space and IME excluded');
  await open();
  console.log('PASS actual modal shortcuts, bare slash editable/terminal/IME exclusions, Tab containment and exact focus restoration');
};
