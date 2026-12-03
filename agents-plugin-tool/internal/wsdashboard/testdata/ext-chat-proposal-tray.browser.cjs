'use strict';
// Real daemon HTTP/SSE and a real deterministic mock adapter; no API interception.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookie, control, rawFixture] = process.argv.slice(2);
const fixture = JSON.parse(rawFixture);

(async () => {
 const browser = await chromium.launch({ headless: true });
 const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: 'dark', locale: 'en-US', reducedMotion: 'reduce' });
 await context.addCookies([{ name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' }]);
 const page = await context.newPage(), errors = [];
 page.on('pageerror', e => errors.push(e.message));
 let frame;
 const api = async path => {
  const response = await context.request.get(base + '/api/ext/chat' + path);
  assert(response.ok(), `${path}: ${response.status()} ${await response.text()}`);
  return response.json();
 };
 const mutations = async () => {
  const response = await context.request.get(control + '/stats');
  assert(response.ok(), await response.text());
  const { calls } = await response.json();
  return calls.filter(call => ['msg/send', 'msg/react'].includes(call.method));
 };
 const proposals = async () => (await api('/proposals?' + new URLSearchParams({ plugin_id: fixture.plugin, workspace_id: fixture.workspace, conv_id: fixture.conversation }))).proposals;
 const translated = key => frame.evaluate(key => window.wsT('js.extchat.' + key), key);
 const row = name => frame.locator(`.ec-proposals .ec-proposal[data-proposal="${fixture.proposals[name].proposal_id}"]`);
 const resolve = async (name, action, status) => {
  const path = '/api/ext/chat/proposals/' + fixture.proposals[name].proposal_id + '/' + action;
  // The completed owner endpoint is the ordering barrier for RPC assertions.
  const completed = page.waitForResponse(r => r.request().method() === 'POST' && r.url() === base + path);
  await row(name).getByRole('button', { name: await translated(action), exact: true }).click();
  const response = await completed;
  assert.equal(response.status(), 200, await response.text());
  const { proposal } = await response.json();
  assert.equal(proposal.status, status);
  assert.equal(proposal.proposer_label, 'Lead Session');
  assert.equal(proposal.proposer_session_key, 'lead-reply-id');
  await row(name).waitFor({ state: 'detached' });
  return proposal;
 };
 try {
  assert.deepEqual(await mutations(), [], 'creating all proposals makes no mutation RPC');
  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#tkadd').waitFor();
  frame = await (await page.locator('.sframe.on').elementHandle()).contentFrame();
  await frame.waitForFunction(() => !!window.WsExtChat);
  await frame.locator('.ec-handle').filter({ hasText: 'Proposal Messenger' }).click();
  await frame.locator('#ecdrawer[open] .ec-title').filter({ hasText: 'Proposal Messenger' }).waitFor();
  await frame.locator('.ec-room-link').filter({ hasText: 'Mock General' }).click();
  const room = frame.locator('.ec-room-slot > .ec-room');
  await room.locator('.ec-room-header strong').filter({ hasText: 'Mock General' }).waitFor();
  const original = room.locator(`.ec-message[data-message="${fixture.message_id}"]`);
  await original.waitFor();
  assert((await original.innerText()).includes('Deterministic mock message seed 42'));
  const tray = room.locator('.ec-proposals');
  for (const name of ['message', 'reaction', 'dismiss']) {
   const proposal = row(name);
   await proposal.waitFor();
   assert.equal(await proposal.locator('.ec-proposal-header small').innerText(), 'Lead Session');
   const mode = name === 'message' ? 'approval' : 'draft';
   assert.equal(await proposal.locator('.ec-proposal-header strong').innerText(), await translated(mode));
   assert.equal(await proposal.locator('textarea').inputValue(), name === 'reaction' ? '👍' : name === 'message' ? 'Owner approved mock message' : 'Dismiss this mock draft');
  }
  assert.equal(await tray.locator('.ec-proposal').count(), 3, 'all pending proposals appear in the existing tray');
  const html = await tray.innerHTML();
  assert(!html.includes(cookie), 'dashboard credential is absent from proposal markup');
  assert(!html.includes('lead-reply-id'), 'tray displays the bound label rather than an identity key');
  const seeded = await proposals();
  assert.equal(seeded.length, 3);
  assert(!JSON.stringify(seeded).includes(cookie), 'proposal API contains no dashboard credential');
  for (const proposal of seeded) {
   assert.equal(proposal.proposer_session_key, 'lead-reply-id', 'stored proposer is the non-credential reply ID');
   assert.equal(proposal.proposer_label, 'Lead Session');
   assert.equal(proposal.status, proposal.mode === 'approval' ? 'awaiting_owner_approval' : 'draft_saved');
  }
  assert.deepEqual(await mutations(), [], 'opening drawer and pending tray sends no messages or reactions');
  console.log('PASS deterministic seed, pending statuses, bound labels and no credential in tray');

  await resolve('dismiss', 'dismiss', 'dismissed');
  assert.deepEqual(await mutations(), [], 'completed dismissal dispatches zero mutation RPCs');
  assert.equal(await tray.locator('.ec-proposal').count(), 2);
  console.log('PASS dismissal dispatches zero msg/send or msg/react RPCs');

  const message = await resolve('message', 'approve', 'sent');
  assert(message.result_ext_msg_id, 'approval returns the real adapter message ID');
  const sent = room.locator(`.ec-message[data-message="${message.result_ext_msg_id}"]`);
  await sent.locator('.ec-message-body').filter({ hasText: 'Owner approved mock message' }).waitFor();
  assert.equal(await room.locator('.ec-message').filter({ hasText: 'Owner approved mock message' }).count(), 1, 'approved message renders once after the adapter echo');
  let calls = await mutations();
  assert.deepEqual(calls.map(call => call.method), ['msg/send']);
  assert.equal(calls[0].params.text_md, 'Owner approved mock message');
  assert.equal(calls[0].params.workspace_id, fixture.workspace);
  assert.equal(calls[0].params.conversation_ext_id, fixture.conversation);
  assert(calls[0].params.client_msg_id, 'approval retains the normalized client ID');
  console.log('PASS owner message approval dispatches one msg/send and renders committed text');

  const reaction = await resolve('reaction', 'approve', 'sent');
  assert.equal(reaction.result_ext_msg_id, fixture.message_id);
  await original.locator('.ec-message-meta .ec-pill.active').filter({ hasText: '👍 1' }).waitFor();
  calls = await mutations();
  assert.deepEqual(calls.map(call => call.method), ['msg/send', 'msg/react']);
  assert.equal(calls[1].params.workspace_id, fixture.workspace);
  assert.equal(calls[1].params.conversation_ext_id, fixture.conversation);
  assert.equal(calls[1].params.ext_msg_id, fixture.message_id);
  assert.equal(calls[1].params.emoji, '👍');
  assert.equal(calls[1].params.action, 'add');
  assert.equal(await tray.locator('.ec-proposal').count(), 0, 'all owner-resolved proposals leave the pending tray');
  const resolved = await proposals();
  for (const name of ['message', 'reaction', 'dismiss']) {
   assert.equal(resolved.find(p => p.proposal_id === fixture.proposals[name].proposal_id).status, name === 'dismiss' ? 'dismissed' : 'sent');
  }
  assert.deepEqual(errors, [], 'no uncaught browser errors');
  console.log('PASS owner reaction approval dispatches one msg/react and renders the reaction');
  console.log('PASS TestExtChatProposalTrayBrowser real daemon/service/mockadapter approval contract');
 } catch (error) {
  console.error('PAGE ERRORS', errors);
  console.error('MUTATION RPCs', await mutations());
  console.error('PROPOSALS', await proposals());
  console.error('UI ERRORS', frame ? await frame.locator('.ec-error').allTextContents() : []);
  throw error;
 } finally {
  await browser.close();
 }
})().catch(error => { console.error(error); process.exitCode = 1; });
