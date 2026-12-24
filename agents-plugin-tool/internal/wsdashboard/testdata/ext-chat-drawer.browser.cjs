'use strict';
// Real daemon HTTP/SSE; the second listener controls only fixture adapter state.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, cookie, control] = process.argv.slice(2);
const captures = process.env.WS_EXT_CHAT_CAPTURES;
const viewport = { width: 1440, height: 1000 };
(async () => {
 const browser = await chromium.launch({ headless: true });
 const context = await browser.newContext({ viewport, colorScheme: 'dark', locale: 'en-US', reducedMotion: 'reduce' });
 await context.addCookies([{ name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' }]);
 const page = await context.newPage(), errors = [], requests = [], writes = [];
 page.on('pageerror', e => errors.push(e.message));
 const consoleErrors = [];
 // HTTP status notices come from the fixture's intentional error responses.
 page.on('console', m => { if (m.type() === 'error' && !m.text().startsWith('Failed to load resource:')) consoleErrors.push(m.text()); });
 page.on('request', r => { requests.push(r.url()); if (r.method() !== 'GET') writes.push({ url: r.url(), body: r.postData() }); });
 let frame, reference, unknownStarted=false;
 const api = async (url, method = 'GET', body) => {
  const answer = await context.request.fetch(base + '/api/ext/chat' + url, { method, headers: { Origin: base }, data: body });
  assert(answer.ok(), `${method} ${url}: ${answer.status()} ${await answer.text()}`);
  return answer.status() === 204 ? null : answer.json();
 };
 const action = async name => { const r = await context.request.post(control + '/' + name); assert(r.ok(), await r.text()); return r.json(); };
 const stats = () => context.request.get(control + '/stats').then(r => r.json());
 const translated = key => frame.evaluate(key => window.wsT(key), 'js.extchat.' + key);
 const btn = async (host, key) => {if(await host.evaluate(n=>n.matches('.ec-message')))await host.hover();return host.getByRole('button', { name: await translated(key), exact: true });};
 const open = async label => {
  await frame.locator('.ec-handle').filter({ hasText: label }).click();
  await frame.locator('#ecdrawer[open] .ec-title').filter({ hasText: label }).waitFor();
 };
 const close = async () => { await frame.locator('#ecdrawer .ec-close').click(); await frame.locator('#ecdrawer[open]').waitFor({state:'detached'}); };
 const tab = async name => { await frame.locator(`.ec-nav[data-tab="${name}"]`).click(); };
 const screenshot = async (name, level, mail = false) => {
  if (!captures) return;
  assert(captures.startsWith('/tmp/') || captures.startsWith('D:/Temp/wschat-p3-captures'), 'capture directory must be temporary');
  fs.mkdirSync(captures, { recursive: true });
  await page.screenshot({ path: path.join(captures, name + '.actual.png') });
  // This mockup predates the current Mail. TestExtMailUXBrowser captures Mail beside its own.
  if (mail) { console.log('CAPTURE', name, captures); return; }
  if (!reference) {
   reference = await context.newPage();
   await reference.goto(pathToFileURL(path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261202/chat-drawer-client/index.html')).href);
  }
  await reference.locator(`[data-level="${level}"]`).click();
  await reference.locator('[data-policy="hide"]').click();
  if (!(await reference.locator('[data-handle-id="dr-team-chat"]').getAttribute('class')).includes('on')) await reference.locator('[data-handle-id="dr-team-chat"]').click();
  if (name === 'popover') await reference.locator('[data-action="open-add-menu"]').click();
  await reference.waitForFunction(()=>document.querySelector('#toast-host').childElementCount===0); await reference.mouse.move(20,500);
  await reference.screenshot({ path: path.join(captures, name + '.reference.png') });
  console.log('CAPTURE', name, captures);
  await page.bringToFront();
 };
 try {
  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#tkadd').waitFor();
  frame = await (await page.locator('.sframe.on').elementHandle()).contentFrame();
  await frame.waitForFunction(() => !!window.WsExtChat);
  const add = frame.locator('#tkadd');
  await add.focus(); await add.press('Enter');
  assert.equal(await frame.locator('#ec-add-popover [role="menuitem"]').count(),4); assert.notEqual(await frame.locator('#ec-add-popover').evaluate(n=>getComputedStyle(n).backgroundColor),'rgba(0, 0, 0, 0)','popover has an opaque tonal surface');
  await frame.locator('#ec-add-popover [role="menuitem"]').nth(1).press('Enter');
  const register = frame.locator('#tkdlg form[data-kind="register"]'); await register.waitFor();
  await register.locator('[name="sid"]').fill('browser-tracker');
  await register.locator('[name="given"]').fill('Ada');
  await register.locator('[name="nid"]').fill('ada');
  await register.locator('button[type="submit"]').click();
  await register.waitFor({state:'hidden'});
  assert((await stats()).tracker_calls.includes('register browser-tracker'), 'universal Tracker choice invokes original AD.register');
  console.log('PASS original Tracker registration through universal +');

  async function addDrawer(plugin, domain, label, workspace = plugin) {
   await add.click(); await frame.locator('#ec-add-popover [role="menuitem"]').nth(domain === 'mail' ? 2 : 0).click();
   const dialog = frame.locator('dialog.ec-dialog[open]'); await dialog.waitFor();
   const selects = dialog.locator('select');
   assert.equal(await selects.first().locator('optgroup').count(), unknownStarted?1:2, 'known and unknown plugin groups follow runtime state');
   if(!unknownStarted)assert.equal(await selects.first().locator('optgroup option[value="unknown"]').count(),1);
   if (domain === 'mail') assert.equal(await selects.first().locator('option[value="lv1"]').count(), 0, 'known unsupported domains omitted');
   await selects.first().selectOption(plugin);
   if (plugin !== 'unknown') await selects.nth(1).locator(`option[value="${workspace}"]`).waitFor({ state:'attached' });
   await selects.nth(1).selectOption(workspace);
   await dialog.locator('input').fill(label);
   await selects.nth(2).selectOption('blue');
   const created=page.waitForResponse(r=>r.request().method()==='POST' && r.url()===base+'/api/ext/chat/drawers');
   await (await btn(dialog, 'add')).click(); const response=await created; assert.equal(response.status(),201,await response.text());
   await frame.locator('.ec-handle').filter({hasText:label}).waitFor();
   await frame.locator('#ecdrawer[open] .ec-title').filter({hasText:label}).waitFor();
   return (await api('/drawers')).drawers.find(d => d.label === label);
  }
  const lv4 = await addDrawer('lv4', 'chat', 'Team Messenger');
  await frame.locator('.ec-message[data-message="rich"]').waitFor();
  assert.equal(lv4.workspace_ext_id,'lv4'); assert.equal(lv4.accent,'blue');
  assert.equal(lv4.unread_count,3); assert.equal(lv4.unread_mention_count,1);
  assert.equal(await frame.locator('.ec-header select').count(),0,'pinned workspace hides switcher');
  assert.equal(await frame.locator('.ec-handle .ec-dot').count(),1);
  assert.equal(await frame.locator('.ec-handle .tk-badge').innerText(),'@1');
  await frame.locator('.ec-overflow summary').click(); await (await btn(frame.locator('.ec-overflow'),'rename')).click();
  const rename=frame.locator('dialog.ec-dialog[open]'); await rename.locator('input').fill('Renamed Messenger'); await rename.locator('select').selectOption('teal');
  await (await btn(rename,'save')).click(); await rename.waitFor({state:'hidden'});
  const renamed=(await api('/drawers')).drawers.find(d=>d.drawer_id===lv4.drawer_id); assert.equal(renamed.label,'Renamed Messenger'); assert.equal(renamed.accent,'teal');
  assert.equal(await frame.locator('.ec-handle').filter({hasText:'Renamed Messenger'}).evaluate(n=>n.style.getPropertyValue('--ec-accent')),'#67d3dc');
  await api('/drawers/'+lv4.drawer_id,'PATCH',{label:'Team Messenger',accent:'blue'}); await frame.locator('.ec-handle').filter({hasText:'Team Messenger'}).waitFor();
  const pills=await frame.locator('#tkhandles .tk-handle').evaluateAll(ns=>ns.map(n=>({id:n.id,x:n.getBoundingClientRect().x,height:n.getBoundingClientRect().height}))); assert(pills.every(p=>p.height===26)); assert.equal(pills.at(-1).id,'tkadd'); assert(pills.at(-1).x>pills[0].x,'universal + stays at the right end');
  await frame.waitForFunction(()=>document.querySelector('#ecdrawer[open] .ec-rail')?.getBoundingClientRect().width===52);
  assert.deepEqual(await frame.locator('.ec-nav').evaluateAll(ns=>ns.map(n=>n.dataset.tab)),['chat','contacts','mail','search']);
  await screenshot('lv4-chat',4);
  const pane = frame.locator('.ec-room-slot > .ec-room');
  const rich = pane.locator('[data-message="rich"]');
  await page.mouse.move(20,930);
  assert.equal(await rich.locator('.ec-message-actions').evaluate(n=>getComputedStyle(n).opacity),'0','committed actions reveal only on hover/focus');
  await rich.hover();
  await frame.waitForFunction(()=>getComputedStyle(document.querySelector('[data-message="rich"] .ec-message-actions')).opacity==='1');
  await rich.locator('.ec-message-actions button').first().focus();
  await page.mouse.move(20,930);
  assert.equal(await rich.locator('.ec-message-actions').evaluate(n=>getComputedStyle(n).opacity),'1','keyboard focus keeps action bar available');
  await pane.locator('.ec-compose-text').focus();
  const sheet=await frame.locator('#ecdrawer .tk-dr-clip').boundingBox();
  assert(sheet.x>=240 && sheet.width<=1180,'drawer preserves stage clearance at desktop width');
  assert(sheet.width<=860,'compact default');
  const resize=frame.locator('.ec-resize-handle'),grip=await resize.boundingBox();
  await page.mouse.move(grip.x+3,grip.y+80);await page.mouse.down();await page.mouse.move(grip.x-100,grip.y+80);await page.mouse.up();
  const resized=await frame.locator('#ecdrawer .tk-dr-clip').boundingBox();
  assert(resized.width>sheet.width+80,'left edge drag widens drawer');
  assert.equal(await frame.evaluate(()=>Number(localStorage.getItem('ws.extchat.drawerWidth'))),resized.width);
  await resize.dblclick();assert.equal((await frame.locator('#ecdrawer .tk-dr-clip').boundingBox()).width,780);


  await rich.locator('.ec-image').scrollIntoViewIfNeeded();
  await frame.waitForFunction(()=>document.querySelector('.ec-image')?.complete && document.querySelector('.ec-image')?.naturalWidth===1);
  assert(requests.some(u=>u.includes('/blobs/resolve?') && u.includes('ext_ref=preview')),'lazy image uses actual daemon HTTP');
  assert.equal(await rich.locator('.ec-image').getAttribute('loading'),'lazy');
  assert.equal(await rich.locator('.ec-card').innerText(),'Release ready\nAll checks passed\nReady to tag.\nRelease ready');
  assert.equal(await rich.locator('.ec-mention').count(),2);
  assert.equal(await rich.locator('.ec-quote').count(),1);
  const file = rich.locator('a.ec-attachment');
  const download = await context.request.get(base + await file.getAttribute('href'));
  assert.equal(await download.text(),'release notes');
  assert.match(download.headers()['content-disposition'],/attachment/);
  assert.equal(download.headers()['x-content-type-options'],'nosniff');
  assert.match(download.headers()['content-security-policy'],/sandbox/);
  assert.equal(await rich.locator('.ec-card a').getAttribute('rel'),'noopener noreferrer'); assert.notEqual(await rich.locator('.ec-card').evaluate(n=>getComputedStyle(n).backgroundColor),'rgba(0, 0, 0, 0)','rich card has a tonal surface');
  assert.equal(await pane.locator('[data-message="unsafe"] .ec-message-body img,[data-message="unsafe"] .ec-message-body script,[data-message="unsafe"] .ec-message-body svg,[href^="javascript:"],[href^="data:"],[onerror],[onload]').count(),0);
  assert.equal(await frame.evaluate(()=>window.__xss),undefined);
  assert.equal(requests.filter(u=>new URL(u).origin!==base).length,0,'no injected or direct upstream fetches');
  await pane.locator('.ec-new').waitFor();
  const dates=pane.locator('.ec-date-sep');await dates.first().waitFor();
  assert.equal(await dates.count(),1,'one local day yields one date separator');
  const date=await dates.first().evaluate(n=>({text:n.textContent.trim(),first:n.parentElement.firstElementChild===n,position:getComputedStyle(n).position,rules:['::before','::after'].map(p=>{const s=getComputedStyle(n,p);return {height:s.height,color:s.backgroundColor};})}));
  assert(date.text && !date.text.includes('Invalid Date'),date.text);
  assert(date.first,'date separator precedes the first message');assert.equal(date.position,'static','date separator scrolls inline');
  for(const rule of date.rules){assert.equal(rule.height,'1px');assert.notEqual(rule.color,'rgba(0, 0, 0, 0)');}
  assert.deepEqual({errors,consoleErrors},{errors:[],consoleErrors:[]},'date separators render without console or page errors');
  assert.equal(await pane.locator('[data-message="thread"]').count(),0,'thread reply stays out of main timeline');
  assert.equal(await pane.locator('[data-message="quote"] .ec-bubble > .ec-quote').count(),1,'quoted preview is inline');
  await (await btn(pane.locator('[data-message="root"]'), 'thread')).click();
  await frame.locator('.ec-thread [data-message="thread"]').waitFor();
  assert.equal(await frame.locator('.ec-thread [data-message="quote"]').count(),0);
  const dragDrawerTo=async target=>{
    const grip=await frame.locator('.ec-resize-handle').boundingBox();
    const clip=await frame.locator('#ecdrawer .tk-dr-clip').boundingBox();
    await page.mouse.move(grip.x+3,grip.y+80);await page.mouse.down();
    await page.mouse.move(grip.x+3-(target-clip.width),grip.y+80);await page.mouse.up();
    await frame.waitForFunction(w=>Math.abs(document.querySelector('#ecdrawer .tk-dr-clip').getBoundingClientRect().width-w)<1.5,target);
  };
  const detailGeometry=async()=>({detail:await frame.locator('.ec-thread').boundingBox(),timeline:await pane.locator('.ec-timeline').boundingBox()});
  assert.equal(await frame.evaluate(()=>document.querySelector('#ecdrawer').dataset.detailMode),'overlay');
  {const {detail,timeline}=await detailGeometry();assert(detail.x<=timeline.x+1 && detail.x+detail.width>=timeline.x+timeline.width-1,'overlay detail covers the main timeline');}
  await dragDrawerTo(1100);
  await frame.waitForFunction(()=>document.querySelector('#ecdrawer').dataset.detailMode==='split');
  await frame.locator('.ec-thread [data-message="thread"]').waitFor();
  {const {detail,timeline}=await detailGeometry();assert(detail.x>=timeline.x+timeline.width-1,'split detail sits beside the main timeline');}
  await dragDrawerTo(1099);
  await frame.waitForFunction(()=>document.querySelector('#ecdrawer').dataset.detailMode==='overlay');
  await frame.locator('.ec-thread [data-message="thread"]').waitFor();
  {const {detail,timeline}=await detailGeometry();assert(detail.x<=timeline.x+1 && detail.x+detail.width>=timeline.x+timeline.width-1,'returning overlay detail covers the main timeline again');}
  await dragDrawerTo(1100);
  await frame.waitForFunction(()=>document.querySelector('#ecdrawer').dataset.detailMode==='split');
  console.log('PASS responsive 1099/1100 overlay/split transitions with open detail');
  await frame.locator('.ec-thread .ec-detail-close').click();
  await resize.dblclick();await frame.waitForFunction(()=>Math.abs(document.querySelector('#ecdrawer .tk-dr-clip').getBoundingClientRect().width-780)<1.5);
  await (await btn(rich, 'quote')).click();
  await pane.locator('.ec-compose-context:not([hidden])').waitFor();
  await pane.locator('.ec-compose-context button').click(); await pane.locator('.ec-compose-context').waitFor({state:'hidden'});
  const sw = async (host, key) => host.getByRole('switch', { name: await translated(key), exact: true });
  const agent = await sw(pane.locator('.ec-room-prefs'),'agent_read');
  const approval = await sw(pane.locator('.ec-room-prefs'),'allow_approval');
  assert.equal(await agent.getAttribute('aria-checked'),'false');
  assert.equal(await approval.getAttribute('aria-checked'),'false');
  await agent.click(); await approval.click(); await pane.locator('.ec-room-prefs [role="switch"][aria-checked="true"]').nth(1).waitFor();
  await action('approval');
  await pane.locator('.ec-proposal').filter({hasText:'Owner approval'}).waitFor();
  await rich.locator('.ec-card').scrollIntoViewIfNeeded(); await screenshot('rich-proposal',4);
  const draft = pane.locator('.ec-proposal').filter({hasText:'Saved draft'});
  await draft.locator('textarea').fill('Edited saved draft');
  await (await btn(draft,'approve')).click();
  await draft.waitFor({state:'detached'});
  const dismiss = pane.locator('.ec-proposal').filter({hasText:'Dismiss me'});
  await (await btn(dismiss,'dismiss')).click(); await dismiss.waitFor({state:'detached'});
  const owner = pane.locator('.ec-proposal').filter({hasText:'Owner approval'});
  await (await btn(owner,'approve')).click(); await owner.waitFor({state:'detached'});
  assert((await stats()).sends.some(s=>s.text_md==='Edited saved draft'));
  console.log('PASS all six safe AST tags, XSS/unsafe URLs, thread/quote, host controls and explicit draft/approval');

  // Keep references and observe the unaffected row throughout a real committed
  // Upsert/SSE invalidation. The composer remains the active input.
  const composer = pane.locator('.ec-compose-text'); await composer.fill('Unsent live draft'); await composer.focus();
  await frame.evaluate(()=>{
   window.__row=document.querySelector('[data-message="root"]');window.__composer=document.activeElement;window.__changes=[];
   window.__observer=new MutationObserver(rs=>window.__changes.push(...rs));window.__observer.observe(window.__row,{subtree:true,attributes:true,characterData:true,childList:true});
  });
  await action('live');
  await pane.locator('[data-message="live"]').waitFor();
  await pane.locator('[data-message="quote"]').filter({hasText:'Updated quote via SSE'}).waitFor();
  assert.deepEqual(await frame.evaluate(()=>({row:window.__row===document.querySelector('[data-message="root"]'),composer:window.__composer===document.activeElement,value:window.__composer.value,mutations:window.__changes.length})),{row:true,composer:true,value:'Unsent live draft',mutations:0});
  await frame.evaluate(()=>window.__observer.disconnect());
  await composer.fill('retry snapshot');
  await pane.locator('input[type=file]').setInputFiles([{name:'first.txt',mimeType:'text/plain',buffer:Buffer.from('first file')},{name:'second.txt',mimeType:'text/plain',buffer:Buffer.from('second file')}]);
  await (await btn(pane.locator('.ec-composer'),'send')).click();
  const retry = pane.locator('.ec-retry'); await retry.waitFor();assert(await retry.isDisabled(),'rate limited Retry starts disabled');
  await composer.fill('Different new draft');
  await frame.waitForFunction(()=>document.querySelector('.ec-retry') && !document.querySelector('.ec-retry').disabled);
  assert.equal((await stats()).retry_count,1,'expiration enables Retry without automatic sending');
  const retried=page.waitForResponse(r=>r.request().method()==='POST' && r.url().endsWith('/conversations/c/messages') && r.status()===200);
  await retry.click(); await retried; await retry.waitFor({state:'detached'});
  assert.equal((await stats()).retry_count,2);
  assert.equal(await composer.inputValue(),'Different new draft');
  assert.equal(await pane.locator('.ec-message').filter({hasText:'retry snapshot'}).count(),1,'echo-first retry reconciles once');
  await pane.locator('.ec-timeline').evaluate(n=>n.scrollTo({top:n.scrollHeight}));
  // Poll resolved HTTP state in Node: waitForFunction's synchronous predicate
  // treats an async predicate's Promise as truthy before its boolean resolves.
  // Keep the room mounted until the debounced viewport read actually commits.
  const readDeadline=Date.now()+10000;
  let persistedRead;
  do {
   persistedRead=(await api('/plugins/lv4/conversations?workspace_id=lv4')).conversations.find(c=>c.conversation_ext_id==='c');
   if(persistedRead.local_last_read_ts_ms>=40)break;
   await new Promise(resolve=>setTimeout(resolve,50));
  } while(Date.now()<readDeadline);
  assert(persistedRead.local_last_read_ts_ms>=40,JSON.stringify(persistedRead));
  console.log('PERSISTED viewport read',persistedRead.local_last_read_ext_msg_id,persistedRead.local_last_read_ts_ms);
  console.log('PASS real SSE keyed nodes/focus/draft, viewport mark-read and explicit same-ID multipart retry');
  await frame.locator('.ec-sidebar .ec-room-link').filter({hasText:'# history'}).click();
  await pane.locator('[data-message="history-65"]').waitFor();
  await pane.locator('.ec-timeline').hover(); await page.mouse.wheel(0,-12000);
  await pane.locator('[data-message="history-01"]').waitFor();
  await pane.locator('.ec-timeline').hover(); await page.mouse.wheel(0,-12000);
  await pane.locator('[data-message="backfilled"]').waitFor();
  console.log('PASS real cached pagination and deterministic RPC backfill');
  await tab('contacts');
  await frame.locator('.ec-person').filter({hasText:'Alice'}).waitFor();
  await (await btn(frame.locator('.ec-person').filter({hasText:'Alice'}),'open_dm')).click();
  await pane.locator('.ec-room-header strong').filter({hasText:'Direct Alice'}).waitFor();
  await tab('contacts'); await frame.locator('.ec-directory-toggle button').nth(1).click();
  await frame.locator('.ec-org-group').filter({hasText:'Engineering'}).waitFor();
  await frame.locator('.ec-org-group h4').filter({hasText:'Quality'}).waitFor();
  const orgTreeRequests=()=>requests.filter(u=>u.includes('/org-tree')).length;
  const orgRequestsBeforeSearch=orgTreeRequests();
  await frame.locator('.ec-directory input[type=search]').fill('Alice');
  await frame.locator('.ec-org-group .ec-person').filter({hasText:'Alice'}).waitFor();
  assert.equal(orgTreeRequests(),orgRequestsBeforeSearch,'org typing filters the retained snapshot without native refresh RPCs');
  assert.equal(await frame.locator('.ec-org-group h4').filter({hasText:'Quality'}).count(),0,'non-matching org groups are excluded while filtering');
  await frame.locator('.ec-directory input[type=search]').fill('zzzz-no-match');
  await frame.locator('.ec-directory .ec-empty').filter({hasText:await translated('no_results')}).waitFor();
  assert.equal(await frame.locator('.ec-org-group .ec-person').count(),0,'no-results filter excludes every person');
  assert.equal(orgTreeRequests(),orgRequestsBeforeSearch);
  await frame.locator('.ec-directory input[type=search]').fill('');
  await frame.locator('.ec-org-group .ec-person').filter({hasText:'Alice'}).waitFor();
  await frame.locator('.ec-org-group h4').filter({hasText:'Quality'}).waitFor();
  assert.equal(orgTreeRequests(),orgRequestsBeforeSearch,'clearing restores entries from the retained snapshot');
  await frame.locator('.ec-search-form input[type=checkbox]').check();
  await (await btn(frame.locator('.ec-search-form'),'refresh')).click();
  await frame.locator('.ec-org-group h4').filter({hasText:'Quality'}).waitFor();
  await tab('search');
  await frame.locator('.ec-search input[type=search]').fill('searchable');
  await (await btn(frame.locator('.ec-search-form'),'search')).click();
  await frame.locator('.ec-search-hit').filter({hasText:'Release searchable summary'}).waitFor();
  await frame.locator('.ec-search input[type=checkbox]').check();
  await (await btn(frame.locator('.ec-search-form'),'search')).click();
  await frame.locator('.ec-search-hit').filter({hasText:'remote searchable'}).waitFor();
  console.log('PASS Contacts/openDM, native org and local FTS + optional remote search');

  await tab('mail');
  const shell=frame.locator('.em-shell'), reader=shell.locator('.em-reader-pane'), composerPanel=shell.locator('.em-draft-composer-panel'), draftTabs=shell.locator('.em-draft-tab');
  const mailRow=id=>shell.locator(`.em-tree-row-group[data-thread="${id}"]`), mailField=name=>composerPanel.locator('.em-comp-field').nth(['to','cc','bcc','subject'].indexOf(name)).locator('input');
  // The drawer is narrower than 1280px, so folders open over the list.
  const openFolders=async()=>{await shell.locator('.em-sidebar-toggle').click();await shell.locator('.em-folder-row[data-folder="inbox"]').waitFor();};
  const mailFolder=async id=>{await openFolders();await shell.locator(`.em-folder-row[data-folder="${id}"] .em-folder-btn`).click();await shell.locator('.em-sidebar-scrim.open').waitFor({state:'detached'});};
  const mailDrafts=()=>api('/mail/drafts?plugin_id=lv4&workspace_id=lv4').then(r=>r.drafts||[]);
  await openFolders();
  assert.deepEqual(await shell.locator('.em-folder-row').evaluateAll(ns=>Object.fromEntries(ns.filter(n=>['inbox','child'].includes(n.dataset.folder)).map(n=>[n.dataset.folder,n.style.paddingInlineStart]))),{inbox:'0px',child:'12px'},'a nested folder is indented under its parent');
  await shell.locator('.em-folder-row[data-folder="inbox"] .em-folder-btn').click();
  await mailRow('mail').locator('.em-cell-subj-text').filter({hasText:'Release review'}).click();
  await reader.locator('.em-reader-subject').filter({hasText:'Release review'}).waitFor();
  const opened=reader.locator('.em-msg-thread-item[data-message="mail"]'); await opened.locator('.em-msg-card.expanded').waitFor();
  assert((await opened.innerText()).includes('Mail searchable body'));
  await opened.locator('.em-msg-rcpt-summary').click();
  const recipients=await opened.locator('.em-msg-rcpt-details').innerText();
  for(const text of ['team@example.dev','qa@example.dev','audit@example.dev']) assert(recipients.includes(text));
  const star=mailRow('mail').locator('.em-star-input'); assert.equal(await star.isChecked(),true); assert.equal(await star.isDisabled(),true,'without triage support a star is only shown');
  const mailFile=opened.locator('a.em-attach-chip'); assert.equal(await mailFile.count(),1);
  const archived=await mailFile.getAttribute('href'); assert.match(archived,/\/mail\/archive\/blobs\/[0-9a-f]{64}\?/,'mail files are served from the archive');
  const mailDownload=await context.request.get(base+archived); assert.equal(await mailDownload.text(),'release notes'); assert.match(mailDownload.headers()['content-disposition'],/attachment/);
  const [listBox,readerBox]=[await shell.locator('.em-list-pane').boundingBox(),await reader.boundingBox()];
  assert.equal(await shell.locator('.em-mail-workspace').getAttribute('data-layout'),'split-bottom');
  assert(Math.abs(listBox.x-readerBox.x)<1 && Math.abs(listBox.width-readerBox.width)<1 && readerBox.y>=listBox.y+listBox.height-1,'the reader sits under the list at its full width');
  await opened.locator('.em-msg-reply').click(); await composerPanel.waitFor();
  await frame.waitForFunction(()=>document.querySelector('.em-comp-body-area')?.readOnly===false);
  const [panelBox,stripBox,shellBox]=[await composerPanel.boundingBox(),await shell.locator('.em-draft-dock').boundingBox(),await shell.boundingBox()];
  assert(panelBox.x>=shellBox.x-1 && panelBox.x+panelBox.width<=shellBox.x+shellBox.width+1 && panelBox.y+panelBox.height<=stripBox.y+1,'the composer opens above the draft tabs inside Mail');
  assert.equal(await mailField('subject').inputValue(),'Re: Release review'); assert.equal(await mailField('to').inputValue(),'alice@example.dev','a reply goes to the sender');
  assert((await composerPanel.locator('.em-comp-body-area').inputValue()).includes('> Mail searchable body'),'a reply quotes the mail');
  assert.deepEqual((await mailDrafts()).map(d=>[d.in_reply_to,d.source_conversation_ext_id]),[['mail','inbox']]);
  await composerPanel.locator('.em-comp-body-area').fill('held mail');
  await mailField('to').fill('recipient@example.dev');
  await mailField('cc').fill('copy@example.dev');
  await composerPanel.locator('.em-comp-bcc-btn').click(); await mailField('bcc').fill('blind@example.dev');
  await composerPanel.locator('.em-comp-file-input').setInputFiles({name:'reply.txt',mimeType:'text/plain',buffer:Buffer.from('reply file')});
  await composerPanel.locator('.em-comp-att-pill:not([data-state="uploading"])').filter({hasText:'reply.txt'}).waitFor();
  await composerPanel.locator('.em-comp-send-btn').click();
  // The composer locks before the request is stored. RPC entry proves that Send's
  // pending-row transaction committed while the fixture still holds its reply.
  const sendingDeadline=Date.now()+10000;
  while(!(await stats()).sends.some(p=>p.text_md==='held mail')){
   assert(Date.now()<sendingDeadline,'held Mail send reaches the adapter');
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  // A reply belongs to its thread, so the plain folder listing leaves it out.
  const pending=(await api('/plugins/lv4/conversations/a-sent/messages?workspace_id=lv4&thread_root_id=mail')).messages;
  assert.equal(pending.filter(m=>m.delivery_state==='sending' && m.text_md==='held mail').length,1,'pending row stored in deterministic Sent folder before RPC completion');
  assert.equal((await api('/plugins/lv4/conversations/inbox/messages?workspace_id=lv4&thread_root_id=mail')).messages.some(m=>m.text_md==='held mail'),false);
  assert.equal(await draftTabs.count(),1,'the draft stays until the adapter answers'); assert.equal(await draftTabs.locator('.em-draft-tab-close').isDisabled(),true);
  await action('release');
  await draftTabs.waitFor({state:'detached'}); assert.deepEqual(await mailDrafts(),[],'a sent draft is gone');
  await mailFolder('a-sent');
  await shell.locator('.em-tree-row-group .em-cell-subj-text').filter({hasText:'Re: Release review'}).click();
  const sentItem=reader.locator('.em-msg-thread-item[data-message^="sent-"]').filter({hasText:'held mail'}); await sentItem.waitFor();
  assert.equal(await sentItem.count(),1); assert.equal(await sentItem.locator('.em-attach-chip').filter({hasText:'reply.txt'}).count(),1);
  const after=await stats(), sent=after.sends.find(p=>p.text_md==='held mail');
  assert.deepEqual(after.files[after.sends.indexOf(sent)],['reply file'],'the adapter reads the attached file');
  assert.equal(sent.conversation_ext_id,'a-sent');assert.equal(sent.mail_meta.in_reply_to,'mail');assert.equal(sent.thread_root_id,'mail');assert.equal(sent.mail_meta.subject,'Re: Release review');
  assert.deepEqual(sent.mail_meta.to,['recipient@example.dev']);assert.deepEqual(sent.mail_meta.cc,['copy@example.dev']);assert.deepEqual(sent.mail_meta.bcc,['blind@example.dev']);
  const foldersChanged = page.waitForResponse(r=>r.url().includes('/mail/folders?') && r.status()===200);
  await action('fallback'); await foldersChanged;
  await mailFolder('inbox'); await openFolders(); await shell.locator('.em-compose-btn').click(); await composerPanel.waitFor();
  await frame.waitForFunction(()=>document.querySelector('.em-comp-body-area')?.readOnly===false);
  await mailField('to').fill('recipient@example.dev'); await mailField('subject').fill('Fallback note'); await composerPanel.locator('.em-comp-body-area').fill('fallback mail');
  const fallbackSent=page.waitForResponse(r=>r.request().method()==='POST' && /\/mail\/drafts\/[^/]+\/send(\?|$)/.test(r.url()) && r.status()===200);
  await composerPanel.locator('.em-comp-send-btn').click();
  await fallbackSent; await draftTabs.waitFor({state:'detached'});
  await shell.locator('.em-tree-row-group .em-cell-subj-text').filter({hasText:'Fallback note'}).waitFor();
  assert.equal((await stats()).sends.find(p=>p.text_md==='fallback mail').conversation_ext_id,'inbox');
  await close();
  const mailDrawer=await addDrawer('lv4','mail','Work Mail');
  assert.equal(mailDrawer.unread_count,7); assert.equal(mailDrawer.unread_mention_count,0);
  assert.deepEqual(await frame.locator('.ec-nav').evaluateAll(ns=>ns.map(n=>n.dataset.tab)),['chat','contacts','mail','search']);
  assert.equal(await frame.locator('.ec-nav.active').getAttribute('data-tab'),'mail','domain controls landing only');
  await mailFolder('inbox'); await mailRow('mail').locator('.em-cell-subj-text').click(); await opened.locator('.em-msg-card.expanded').waitFor(); await screenshot('mail',4,true);
  await tab('chat'); await pane.locator('[data-message="root"]').waitFor();
  assert.notEqual(await frame.locator('.ec-handle').filter({hasText:'Work Mail'}).locator('.ec-icon path').first().getAttribute('d'),await frame.locator('.ec-handle').filter({hasText:'Team Messenger'}).locator('.ec-icon path').first().getAttribute('d'));
  console.log('PASS dual-domain tabs, Mail hierarchy/detail/reply + pending Sent target and selected fallback');
  await close(); await open('Team Messenger'); await add.click(); await screenshot('popover',4); await page.keyboard.press('Escape');
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  for (const [id, tabs] of [['lv1',['chat','search']],['lv2',['chat','contacts','search']],['lv3',['chat','contacts','search']],['group',['chat','search']]]) {
   await addDrawer(id,'chat',id.toUpperCase());
   await frame.locator('.ec-nav').first().waitFor();
   assert.deepEqual(await frame.locator('.ec-nav').evaluateAll(ns=>ns.map(n=>n.dataset.tab)),tabs);
   await frame.waitForFunction(()=>document.querySelector('#ecdrawer[open] .ec-rail')?.getBoundingClientRect().width===52);
   if (id==='lv1' || id==='group') {
    assert.equal(await frame.locator('.ec-message-actions button,.ec-message-actions select,.ec-tools button').count(),0,'unsupported actions hidden');
   }
   if (id==='group') {
    assert.equal(await frame.locator('.ec-room-link').filter({hasText:'#'}).count(),0,'channels:false fabricates no Channels');
    assert.equal(await frame.locator('.ec-room-link').filter({hasText:'Release group'}).count(),1);
    assert.equal(await frame.locator('.ec-room-link').filter({hasText:'Alice DM'}).count(),1);
   }
   await screenshot(id+'-rail',id==='group'?1:Number(id.slice(-1)));
   if (id==='lv2') {
    await tab('contacts'); await frame.locator('.ec-directory-toggle button').nth(1).click(); await frame.locator('.ec-org-group').filter({hasText:'Engineering'}).waitFor();
    assert((await frame.locator('.ec-org-group').innerText()).includes('Alice'),'department fallback includes cached user');
    const org = await api('/plugins/lv2/org-tree?workspace_id=lv2');assert.equal(org.fallback_mode,'department_group');
   }
   await close();
  }
  const unsupported = await context.request.post(base+'/api/ext/chat/drawers',{headers:{Origin:base},data:{plugin_id:'lv1',domain:'mail',label:'Invalid'}});
  assert.equal(unsupported.status(),400);
  await addDrawer('unknown','mail','Unknown Mail','');
  await frame.locator('.ec-empty').filter({hasText:await translated('unknown_until_started')}).waitFor();
  assert.equal(await frame.locator('.ec-dot.off').count(),1);
  await action('unsupported'); unknownStarted=true;
  await frame.locator('.ec-empty').filter({hasText:await translated('unsupported')}).waitFor();
  async function removeEmpty() {
   const remove=await btn(frame.locator('.ec-empty'),'remove_drawer');
   await remove.focus(); await remove.press('Space',{delay:1700});
   await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  }
  await removeEmpty();
  await addDrawer('gone','chat','Removed Workspace');await action('remove-workspace');
  await frame.locator('.ec-empty').filter({hasText:await translated('workspace_removed')}).waitFor();await removeEmpty();
  console.log('PASS Lv1-Lv4/group capability Hide, department fallback, unsupported domain and removed workspace');

  await open('Team Messenger');
  await frame.waitForFunction(()=>document.documentElement.hasAttribute('data-lifted'));
  // Keyboard rail handoff must close the drawer and lower the frame.
  await frame.locator('.ec-compose-text').focus();
  await page.keyboard.press('Control+Backquote');
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  await frame.waitForFunction(()=>!document.documentElement.hasAttribute('data-lifted'));
  await page.keyboard.press('Control+Backquote'); await page.waitForFunction(()=>!document.documentElement.classList.contains('rail-open'));
  await open('Team Messenger');
  await page.locator('#railbtn').press('Control+Backquote');
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  await frame.waitForFunction(()=>!document.documentElement.hasAttribute('data-lifted'));
  await page.locator('#railbtn').press('Control+Backquote'); await page.waitForFunction(()=>!document.documentElement.classList.contains('rail-open'));
  await open('Team Messenger');
  await frame.locator('#tkh-team').click();
  await frame.locator('#tkdrawer[open]').waitFor({state:'attached'}); await frame.locator('#tkdrawer .tk-dr-clip').waitFor();
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  await open('Team Messenger');
  await frame.locator('#tkdrawer[open]').waitFor({state:'detached'});
  await frame.locator('.ec-close').focus();await page.keyboard.press('Escape');
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  await open('Team Messenger');
  await frame.locator('#ecdrawer .ec-header').click();
  await page.mouse.click(20,930);
  await frame.locator('#ecdrawer[open]').waitFor({state:'detached'});
  const aggregate=await addDrawer('lv4','chat','All Workspaces',''); assert.equal(aggregate.workspace_ext_id,''); assert.equal(aggregate.unread_count,5);
  const workspace=frame.locator('.ec-header select'); assert.equal(await workspace.locator('option').count(),2); await workspace.selectOption('lv4');
  await frame.locator('.ec-room-link').filter({hasText:'release-ops'}).waitFor(); await workspace.selectOption('lv4-alt'); await frame.locator('.ec-room-link').filter({hasText:'Other room'}).waitFor(); await close();
  const before = await frame.locator('.ec-handle').count();
  await frame.evaluate(()=>{window.__add=document.getElementById('tkadd');window.__handles=[...document.querySelectorAll('.ec-handle')];});
  await action('tracker-change');
  await frame.locator('#tkh-second').waitFor();
  assert.equal(await frame.locator('.ec-handle').count(),before);
  assert.equal(await frame.locator('#tkadd').count(),1);
  assert(await frame.evaluate(()=>window.__add===document.getElementById('tkadd') && window.__handles.every(n=>n.isConnected)),'Tracker rebuild preserves external handles and universal +');
  await add.click();await frame.locator('#ec-add-popover:not([hidden])').waitFor();await page.keyboard.press('Escape');
  await frame.locator('#ec-add-popover:not([hidden])').waitFor({state:'hidden'});
  console.log('PASS Tracker rebuild/mutual exclusion/outside/Escape and rail/frame lift keyboard parity');
  const read=(await api('/plugins/lv4/conversations?workspace_id=lv4')).conversations.find(c=>c.conversation_ext_id==='c');
  assert(read.local_last_read_ts_ms>=40,'persisted viewport read survives drawer/workspace changes');
  await api('/plugins/lv4/conversations/c/mark-read','POST',{workspace_id:'lv4',up_to_ext_msg_id:'root',up_to_ts_ms:10});
  const reread=(await api('/plugins/lv4/conversations?workspace_id=lv4')).conversations.find(c=>c.conversation_ext_id==='c'); assert.equal(reread.local_last_read_ts_ms,read.local_last_read_ts_ms); assert.equal(reread.unread_count,3);
  assert(writes.some(w=>w.url.endsWith('/sync-now') && JSON.parse(w.body).conversation_ext_id==='c'),'opening room invokes sync');
  await add.click(); await frame.locator('#ec-add-popover [role=menuitem]').nth(3).press('Enter');
  await page.locator('#workflow-settings[open]').waitFor(); await page.frameLocator('#workflow-settings-card > iframe').locator('[data-ext-panel]').waitFor();
  assert.deepEqual(errors,[],'no uncaught browser errors');
  console.log('PASS TestExtChatDrawerBrowser live daemon seeded browser contract');
 } catch(e) {
  if(captures) {fs.mkdirSync(captures,{recursive:true});await page.screenshot({path:path.join(captures,'failure.actual.png')});}
  console.error('PAGE ERRORS',errors); console.error('PROPOSALS',await api('/proposals')); console.error('UI ERRORS',frame?await frame.locator('.ec-error').allTextContents():[]); console.error('WRITES',writes.slice(-12));throw e;
 } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
