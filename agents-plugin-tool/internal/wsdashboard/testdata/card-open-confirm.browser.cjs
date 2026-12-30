'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { dashboard, session, run } = require('./outside-parity.browser.cjs');
const [base, away, control] = process.argv.slice(2);
const route = base + '/api/card-open/confirm';
const prompt = '.ws-card-confirm';
const file = path.join(away, 'review.txt'), dir = path.join(away, 'dir');

async function agent(action) {
  const response = await fetch(control + '/' + action, { method: 'POST' });
  assert.ok(response.ok, action);
  if (response.status !== 204) return response.json();
}

function observe(tab) {
  tab.loads = [];
  tab.decisions = [];
  tab.page.on('request', r => {
    const { pathname, searchParams } = new URL(r.url());
    if (r.url().startsWith(route + '/')) tab.decisions.push(r.postDataJSON());
    if (/\/fs\/(outside|ocap|oview|ofile|preview)\b/.test(pathname) ||
        [...searchParams.values(), r.postData()].some(value => value?.includes(away))) tab.loads.push(pathname);
  });
}

const events = tab => tab.events.filter(e => e.event === 'card-open').map(e => e.data);
const board = frame => frame.locator('.bcard[data-kind="preview"], .bcard[data-kind="explorer"]');

async function pending(tab, id, target, kind) {
  const card = tab.frame.locator(prompt).filter({ hasText: target });
  await card.waitFor();
  assert.deepEqual(events(tab).at(-1), { request_id: id, kind: 'confirm', focus: true });
  assert.equal(await card.locator('code').textContent(), target);
  const question = await tab.frame.evaluate(k => window.wsT('js.card.confirm.' + k), kind);
  assert.equal(await card.locator('strong').textContent(), question);
  assert.deepEqual(await card.evaluate(el => [el, ...el.querySelectorAll('button')].map(n => n.dataset.wsDomExclude)),
    ['1', '1', '1']);
  assert.equal(await card.locator('iframe, img, audio, video, pre, a').count(), 0);
  const labels = await tab.frame.evaluate(() => [window.wsT('js.card.confirm.open'), window.wsT('js.dc.confirm.dismiss')]);
  assert.equal(await card.textContent(), question + target + labels.join(''));
  return card;
}

// Exercise the production shell-to-session bridge directly. A neighboring
// button proves traversal reached the prompt, then its held ref moves under
// exclusion to exercise the separate guard at the moment of dispatch.
async function bridge(page, op, params) {
  return page.evaluate(({ op, params }) => new Promise(resolve => {
    const child = document.querySelector('iframe.sframe.on').contentWindow;
    const id = crypto.randomUUID();
    function reply(e) {
      if (e.origin !== location.origin || e.source !== child ||
          e.data?.wsShell !== 'daemon-bridge-res' || e.data.id !== id) return;
      window.removeEventListener('message', reply);
      resolve(e.data);
    }
    window.addEventListener('message', reply);
    child.postMessage({ wsShell: 'daemon-bridge-req', id, op, params }, location.origin);
  }), { op, params });
}

async function guard(tab, card) {
  await card.evaluate(el => {
    const probe = document.createElement('button');
    probe.id = 'neighbor';
    probe.textContent = 'neighbor control';
    document.body.append(probe);
    for (const b of el.querySelectorAll('button')) b.dataset.wsProbe = 'private-action';
  });
  const generation = 41;
  const snapshot = await bridge(tab.page, 'dom.snapshot', { generation });
  assert.equal(snapshot.ok, true);
  assert.equal(snapshot.payload.reply_id, 'livesession');
  const neighbor = snapshot.payload.nodes.find(node => node.name === 'neighbor control');
  assert.ok(neighbor?.ref);
  assert.doesNotMatch(JSON.stringify(snapshot.payload.nodes), /private-action|review\.txt/);
  await card.evaluate(el => el.append(document.querySelector('#neighbor')));
  const denied = await bridge(tab.page, 'ui.click_ref', { generation, ref: neighbor.ref });
  assert.equal(denied.error, 'denied');
  await card.evaluate(el => {
    el.querySelector('#neighbor').remove();
    el.querySelector('.ws-card-confirm-approve').click();
    el.querySelector('.ws-card-confirm-dismiss').click();
  });
  assert.equal(await card.locator('button:enabled').count(), 2);
  assert.deepEqual(tab.decisions, []);
}

async function decide(tab, card, action, id, status, problem) {
  if (problem) {
    // Two consumed requests can leave identical warnings on screen together.
    await tab.frame.locator('.wstoast.warn').evaluateAll(nodes => {
      for (const node of nodes) node.dataset.testPrevious = '1';
    });
  }
  const [response] = await Promise.all([
    tab.page.waitForResponse(r => r.url() === route + '/' + action),
    card.locator('.ws-card-confirm-' + action).click(),
  ]);
  assert.equal(response.status(), status);
  assert.deepEqual(response.request().postDataJSON(), { request_id: id });
  await card.waitFor({ state: 'detached' });
  if (problem) {
    const text = await tab.frame.evaluate(k => window.wsT('js.card.confirm.' + k), problem);
    assert.ok(text && text !== 'js.card.confirm.' + problem);
    await tab.frame.locator('.wstoast.warn:not([data-test-previous]) .wst-body', { hasText: text }).waitFor();
  }
}

run(async browser => {
  const owner = await dashboard(browser);
  const peer = await dashboard(browser, {}, owner.page.context());
  observe(owner);
  observe(peer);
  const id = await agent('file');
  await pending(owner, id, file, 'file');
  const other = await pending(peer, id, file, 'file');
  const [metadata] = await Promise.all([
    owner.page.waitForResponse(r => r.url() === route + '?request_id=' + id),
    owner.page.reload(),
  ]);
  const detail = await metadata.json();
  assert.deepEqual(detail, {
    request_id: id, resolved_path: file, target_kind: 'file', line: 2, expires_at: detail.expires_at,
  });
  owner.frame = await session(owner.page);
  const card = await pending(owner, id, file, 'file');
  await guard(owner, card);
  for (const tab of [owner, peer]) {
    assert.deepEqual(tab.loads, []);
    assert.equal(await board(tab.frame).count(), 0);
    assert.equal(await tab.frame.evaluate(p => Object.values(localStorage).some(v => v.includes(JSON.stringify(p))), file), false);
  }

  await decide(owner, card, 'approve', id, 200);
  const preview = owner.frame.locator('.bcard[data-kind="preview"]');
  await preview.locator('.pv-txt', { hasText: 'private review contents' }).waitFor();
  await preview.locator('.pv-mark').waitFor({ state: 'attached' });
  assert.deepEqual(await owner.frame.evaluate(() => window.WsCards.list('preview').map(c =>
    [c.data.path, c.data.out, c.data.line])), [[file, true, 2]]);
  assert.ok(owner.loads.includes('/s/livesession/fs/outside'));
  assert.deepEqual(owner.decisions, [{ request_id: id }]);
  await decide(peer, other, 'approve', id, 410, 'expired');

  const dismissID = await agent('dismiss');
  const dismissPath = path.join(away, 'secret.txt');
  const dismiss = await pending(owner, dismissID, dismissPath, 'file');
  const stale = await pending(peer, dismissID, dismissPath, 'file');
  await decide(owner, dismiss, 'dismiss', dismissID, 204);
  await decide(peer, stale, 'approve', dismissID, 410, 'expired');

  const dirID = await agent('dir');
  const folder = await pending(owner, dirID, dir, 'dir');
  await pending(peer, dirID, dir, 'dir');
  assert.equal(await owner.frame.locator('.bcard[data-kind="explorer"]').count(), 0);
  assert.ok(!owner.loads.some(p => p.endsWith('/fs/list')));
  await decide(owner, folder, 'approve', dirID, 200);
  await owner.frame.locator('.bcard[data-kind="explorer"] .fentry[data-entry="secret.txt"]').waitFor();
  assert.deepEqual(await owner.frame.evaluate(() => window.WsCards.list('explorer').map(c => c.explorer.location())),
    [{ root: dir, dir: '' }]);

  assert.ok(owner.loads.some(p => p.endsWith('/fs/list')));
  const ids = [id, dismissID, dirID];
  if (process.platform !== 'win32') {
    const movedID = await agent('moved');
    ids.push(movedID);
    const moved = path.join(away, 'moved.txt');
    const before = await pending(owner, movedID, moved, 'file');
    await pending(peer, movedID, moved, 'file');
    fs.renameSync(moved, moved + '.old');
    fs.symlinkSync(file, moved);
    await decide(owner, before, 'approve', movedID, 409, 'moved');
  }

  // A later publication is a barrier on both streams for prior decisions.
  const expiredID = await agent('dismiss');
  ids.push(expiredID);
  const expired = await pending(owner, expiredID, dismissPath, 'file');
  await pending(peer, expiredID, dismissPath, 'file');
  await agent('expire');
  await decide(owner, expired, 'approve', expiredID, 410, 'expired');
  const notices = ids.map(request_id => ({ request_id, kind: 'confirm', focus: true }));
  assert.deepEqual(events(peer), notices);
  assert.deepEqual(events(owner), [notices[0], ...notices], 'only the pending prompt replays on reload');
  assert.deepEqual(peer.loads, []);
  assert.equal(await board(peer.frame).count(), 0);
  assert.equal(await board(owner.frame).count(), 2);

  // Approved session cards restore from this browser. A second visit must
  // neither ask again nor consume another decision.
  const decisions = owner.decisions.length;
  await owner.page.reload();
  const restored = await session(owner.page);
  await restored.locator('.pv-txt', { hasText: 'private review contents' }).waitFor();
  await restored.locator('.bcard[data-kind="explorer"] .fentry[data-entry="secret.txt"]').waitFor();
  assert.equal(await restored.locator(prompt).count(), 0);
  assert.equal(owner.decisions.length, decisions);
  assert.deepEqual([...owner.errors, ...peer.errors], []);
  console.log('Pending replay, DOM bridge exclusion, trusted decisions, one-shot diagnostics and two-tab isolation passed');
}).catch(e => { console.error(e); process.exitCode = 1; });
