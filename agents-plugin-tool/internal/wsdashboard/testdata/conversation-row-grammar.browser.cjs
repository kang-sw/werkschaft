// Real dashboard fixture; screenshots require explicit WS_CONVO_SHOTS opt-in.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, fixture, shots] = process.argv.slice(2);
const live = JSON.parse(fs.readFileSync(fixture, 'utf8'));
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const width of [1200,760]) for (const theme of ['dark','light']) {
   const context = await browser.newContext({viewport:{width,height:1000}, colorScheme:theme});
   const errors=[];
   let approvals=[{id:'fixture-allow',tool:'Bash',input:{command:'go test ./internal/wsdashboard'},description:'Run the dashboard tests',tool_use_id:'grammar-approval-call',started_at:Date.now()}, {id:'fixture-pending',tool:'Read',input:{file_path:'dashboard-conversation.css'},description:'Read the conversation styles',started_at:Date.now()+1}];
   await context.route('**/agents/livesession', route=>route.fulfill({json:{id:'livesession',status:'running',can_control:true,approvals}}));
   await context.route('**/agents/livesession/approvals/*', async route=>{
    approvals=approvals.filter(a=>a.id!==route.request().url().split('/').pop());
    await route.fulfill({json:{id:'livesession',status:'running',can_control:true,approvals}});
   });
   await context.route('**/s/livesession?frame=1*', async route=>{
    const response=await route.fetch();
    let body=await response.text();
    body=body.replace('<html ', '<html data-hosted="1" ');
    if(!body.includes('id="apbox"')) body=body.replace('<div id="convo" class="convo">','<div id="convo" class="convo"><div class="apbox" id="apbox" hidden></div>');
    await route.fulfill({response,body});
   });
   const page=await context.newPage();
   page.on('pageerror', e=>errors.push(e.message));
   await page.goto(base+'/s/livesession');
   const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
   // Mail rows remain visible in the flat chronological stream.
   await frame.locator('.mailline:visible').first().waitFor();
   await frame.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
   await frame.locator('.boundary-badge.au-sysrow').waitFor({timeout:5000});
   await frame.locator('[data-event-id="grammar-hook"]').first().waitFor({state:'attached',timeout:5000});
   assert.equal(await frame.locator('.centries > [data-event-id="grammar-progress"]').count(),0,'tool progress never stands alone');
   assert(await frame.locator('.conv-audit-items [data-event-id="grammar-hook"]').count()>0,'hook belongs in an expansion');
   for(const sel of ['.mailline.sent','.mailline.recv','.child-report','.agent-note']) {
    assert(await frame.locator(sel+'.turn-trigger').count()>0,sel+' has turn-trigger accent');
   }
   const count=await frame.locator('.conv-row').count();
   assert(count>0,'real conversation rows rendered');
   assert(await frame.locator('article.wbeffects.wbupdate').count()>0,'expanded whiteboard card');
   assert(await frame.locator('.turnline').count()>0,'turn summary rendered');
   // Measure a visible Tier 3-2 mail trace row as the one-line baseline (tightened normal Sumi height: 22px).
   const traceHeight=await frame.locator('.mailline:not(.agent-note):not(.child-report):not(.agent-card) > summary:visible').first().evaluate(el=>el.getBoundingClientRect().height);
   assert(Math.abs(traceHeight-22)<=0.5,`${width}/${theme}: normal mail trace height expected 22px, got ${traceHeight}px`);
   const agentCardHeight=await frame.locator('.mailline:is(.agent-note, .child-report, .agent-card) > summary:visible').first().evaluate(el=>el.getBoundingClientRect().height);
   assert(Math.abs(agentCardHeight-34)<=1,`${width}/${theme}: Tier 3-1 agent card height expected 34px unchanged, got ${agentCardHeight}px`);
   const mailAccent=await frame.evaluate(()=>{
    const probe=document.createElement('span');
    probe.style.color='var(--sumi-mail)';
    document.body.appendChild(probe);
    const color=getComputedStyle(probe).color;
    probe.remove();
    return color;
   });
   const collapsedRows=frame.locator('.conv-row:not(.aph):not(.mh)');
   for(const row of await collapsedRows.elementHandles()) {
    const metrics=await row.evaluate(el=>({
     classes:el.className,
     text:el.textContent.trim().slice(0,160),
     height:el.getBoundingClientRect().height,
     whiteSpace:getComputedStyle(el.querySelector('.row-content')).whiteSpace,
     contentColor:getComputedStyle(el.querySelector('.row-content :is(.mpeer, b)') || el.querySelector('.row-content')).color,
     iconColor:getComputedStyle(el.querySelector('.row-icon :is(.arr, .i, .li)') || el.querySelector('.row-icon')).color,
     isMail:!!el.closest('.mail-notification') || !!el.querySelector('.mail-icon'),
     isTier31Card:!!el.closest('.agent-note, .child-report, .agent-card') || el.classList.contains('au-kind-subagent')
    }));
    assert.equal(metrics.whiteSpace,'nowrap','collapsed row content stays on one line');
    // Every flat trace and footer stays on one line; Tier 3-1 agent/subagent cards stay at 34px.
    const baseline=metrics.isTier31Card?agentCardHeight:traceHeight;
    const slack=4;
    assert(metrics.height<=baseline+slack,`collapsed row stays one trace line (${metrics.height}px vs ${baseline}px; ${metrics.classes}; ${metrics.text})`);
    if(metrics.isMail) {
     assert.equal(metrics.iconColor,mailAccent,'mail icon uses the Sumi mail tier');
     assert.equal(metrics.contentColor,mailAccent,'trigger mail name uses the Sumi mail tier');
    }
   }
   for(const height of await frame.locator('.turnline > summary').evaluateAll(rows=>rows.map(el=>el.getBoundingClientRect().height))) {
    assert(height<=traceHeight+4,`turn summary stays one trace line (${height}px vs ${traceHeight}px)`);
   }
   // Retain collapsed and expanded examples in the same capture.
   await frame.locator('details.turnline').last().evaluate(el=>el.open=true);
   for (const row of await frame.locator('.au-call-details > summary, .mailline > summary, .mail-notification > summary, .turnline > summary').elementHandles()) {
    assert.equal(await row.evaluate(el=>[...el.querySelectorAll('.row-chevron')].some(c=>getComputedStyle(c).display!=='none')),false,'trace chevron hidden');
    assert(!(await row.textContent()).includes('✓'),'trace has no success check');
   }
   // Mail rows share the quiet borderless tool-row visual tone (no outline box, compact font).
   const mailTone=await frame.locator('.mailline:not(.agent-note):not(.child-report):not(.agent-card) > summary.conv-row').first().evaluate(el=>{
    const cs=getComputedStyle(el);
    return { boxShadow: cs.boxShadow, borderTopWidth: cs.borderTopWidth, fontSize: parseFloat(cs.fontSize) };
   });
   assert.equal(mailTone.boxShadow,'none','mail row has no inset border/shadow box');
   assert.equal(mailTone.borderTopWidth,'0px','mail row has no outline border');
   assert(mailTone.fontSize<=12,`mail row font size aligns with tool rows (${mailTone.fontSize}px)`);

   // Zero-scroll-shift direct Audit UI opening on tool rows, hidden .au-lens, and single-click outside dismissal.
   const flatCall=frame.locator('.au-call-details').filter({has:frame.locator('[data-call="grammar-call"]')}).first();
   await flatCall.evaluate(el=>{el.open=false;});
   assert.equal(await flatCall.locator('summary .au-lens').evaluate(el=>getComputedStyle(el).display),'none','.au-lens is hidden');
   const scrollHBefore=await frame.evaluate(()=>document.getElementById('convo').scrollHeight);
   await flatCall.locator('summary .au-tool').click();
   assert.equal(await flatCall.evaluate(el=>el.open),false,'tool summary click never toggles inline details open');
   assert.equal(await frame.evaluate(()=>document.getElementById('convo').scrollHeight),scrollHBefore,'tool click causes zero scrollHeight shift');
   await frame.locator('.au-win').first().waitFor({timeout:5000});
   // Single click outside .au-win dismisses unpinned window immediately (sheet backdrop in narrow view, #convo in wide view).
   const sheetBackdrop=frame.locator('.au-sheet-backdrop');
   if(await sheetBackdrop.isVisible()) {
    const convoBox=await frame.locator('#convo').boundingBox();
    await sheetBackdrop.click({position:{x:Math.round(convoBox.x+8),y:Math.round(convoBox.y+8)}});
   } else {
    await frame.locator('#convo').click({position:{x:8,y:8}});
   }
   await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);

   // Mail row click opens Audit UI directly (zero scroll shift) and Escape dismisses.
   const mailDet=frame.locator('details.mailline:not(.agent-note):not(.child-report):not(.agent-card)').first();
   await mailDet.locator('> summary').click();
   assert.equal(await mailDet.evaluate(el=>el.open),false,'mail summary click never toggles inline details open');
   assert.equal(await frame.evaluate(()=>document.getElementById('convo').scrollHeight),scrollHBefore,'mail click causes zero scrollHeight shift');
   await frame.locator('.au-win').first().waitFor({timeout:5000});
   assert.equal(await mailDet.locator('> summary').evaluate(el=>el.classList.contains('au-sel')),true,'active mail summary marks .au-sel');
   await page.keyboard.press('Escape');
   await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);
   assert.equal(await mailDet.locator('> summary').evaluate(el=>el.classList.contains('au-sel')),false,'closing mail Audit UI clears .au-sel');

   // Turn summary click opens headerless floating popup card (#d-conv-pop) with zero scroll shift;
   // clicking an item inside opens Audit UI, and Escape/outside-click dismisses popup.
   const turnWithAudit=frame.locator('details.turnline[data-has-audit]').first();
   if((await turnWithAudit.count())>0) {
    await turnWithAudit.locator('> summary').click();
    assert.equal(await turnWithAudit.evaluate(el=>el.open),false,'turn summary click never toggles inline details open');
    assert.equal(await frame.evaluate(()=>document.getElementById('convo').scrollHeight),scrollHBefore,'turn summary click causes zero scrollHeight shift');
    const pop=frame.locator('#d-conv-pop');
    await pop.waitFor({state:'visible',timeout:5000});
    assert.equal(await pop.locator('.d-conv-pop-hd').count(),0,'floating popup card has no redundant header bar');
    await page.keyboard.press('Escape');
    await frame.waitForFunction(()=>document.getElementById('d-conv-pop')?.hidden===true);
    // Re-open and click an item inside popup -> closes popup and opens Audit UI.
    await turnWithAudit.locator('> summary').click();
    await pop.waitFor({state:'visible',timeout:5000});
    const popItem=pop.locator('.au-hid[data-event-id]').first();
    // Pop-list .au-hid clones hide the .au-tok spacer and keep their previous geometry (Decision 3892).
    const popTokDisplay=await popItem.locator('> .row-time > .au-tok').evaluate(el=>getComputedStyle(el).display);
    assert.equal(popTokDisplay,'none',`${width}/${theme}: #d-conv-pop .au-hid .au-tok spacer must stay display:none`);
    await popItem.click();
    await frame.waitForFunction(()=>document.getElementById('d-conv-pop')?.hidden===true);
    await frame.locator('.au-win').first().waitFor({timeout:5000});
    await page.keyboard.press('Escape');
    await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);
   }

   assert.equal(await frame.locator('.au-turn-tool').count(),0,'inline entries are not duplicated as turn references');

   // Right-column X-alignment: tool row (.au-dur), mail row (time.t), and standalone
   // .au-hid row (time) share one vertical axis within <= 1px, and .au-hid's empty
   // .au-tok stays as an invisible >=34px placeholder matching populated .au-tok width.
   const rightAlign=await frame.evaluate(()=>{
    const tool=document.querySelector('#convo .conv summary.au-row[data-call="grammar-call"]');
    const mail=document.querySelector('#convo .conv .mailline:not(.agent-note):not(.child-report):not(.agent-card) > summary.conv-row');
    const hid=document.querySelector('#convo .conv > .au-hid:not(.au-kind-subagent)');
    if(!tool||!mail||!hid) return null;
    const tDur=tool.querySelector(':scope > .au-right > .au-dur');
    const tTok=tool.querySelector(':scope > .au-right > .au-tok');
    const mTime=mail.querySelector(':scope > .au-right > time.t');
    const mTok=mail.querySelector(':scope > .au-right > .au-tok');
    const hTime=hid.querySelector(':scope > .row-time.au-right > time');
    const hTok=hid.querySelector(':scope > .row-time.au-right > .au-tok');
    return {
     toolH:Math.round(tool.getBoundingClientRect().height*100)/100,
     mailH:Math.round(mail.getBoundingClientRect().height*100)/100,
     hidH:Math.round(hid.getBoundingClientRect().height*100)/100,
     toolAxisRight:tDur?Math.round(tDur.getBoundingClientRect().right*100)/100:NaN,
     mailAxisRight:mTime?Math.round(mTime.getBoundingClientRect().right*100)/100:NaN,
     hidAxisRight:hTime?Math.round(hTime.getBoundingClientRect().right*100)/100:NaN,
     toolTokText:tTok?tTok.textContent.trim():'',
     toolTokWidth:tTok?Math.round(tTok.getBoundingClientRect().width*100)/100:NaN,
     mailTokText:mTok?mTok.textContent.trim():'',
     mailTokWidth:mTok?Math.round(mTok.getBoundingClientRect().width*100)/100:NaN,
     hidTokText:hTok?hTok.textContent.trim():'',
     hidTokDisplay:hTok?getComputedStyle(hTok).display:'',
     hidTokVisibility:hTok?getComputedStyle(hTok).visibility:'',
     hidTokWidth:hTok?Math.round(hTok.getBoundingClientRect().width*100)/100:NaN,
    };
   });
   assert(rightAlign,`${width}/${theme}: missing grammar-call, mail, or standalone .au-hid row for right-column alignment check`);
   assert(Math.abs(rightAlign.toolH-22)<=0.5,`${width}/${theme}: grammar-call height expected 22px, got ${rightAlign.toolH}px`);
   assert(Math.abs(rightAlign.mailH-22)<=0.5,`${width}/${theme}: mail height expected 22px, got ${rightAlign.mailH}px`);
   assert(Math.abs(rightAlign.hidH-22)<=0.5,`${width}/${theme}: standalone .au-hid height expected 22px, got ${rightAlign.hidH}px`);
   assert(Math.abs(rightAlign.toolAxisRight-rightAlign.mailAxisRight)<=1,`${width}/${theme}: tool .au-dur right (${rightAlign.toolAxisRight}) vs mail time right (${rightAlign.mailAxisRight}) drifted > 1px`);
   assert(Math.abs(rightAlign.hidAxisRight-rightAlign.mailAxisRight)<=1,`${width}/${theme}: standalone .au-hid time right (${rightAlign.hidAxisRight}) vs mail time right (${rightAlign.mailAxisRight}) drifted > 1px`);
   assert.equal(rightAlign.hidTokText,'',`${width}/${theme}: standalone .au-hid expected empty .au-tok spacer`);
   assert.notEqual(rightAlign.hidTokDisplay,'none',`${width}/${theme}: standalone .au-hid empty .au-tok must not collapse`);
   assert.equal(rightAlign.hidTokVisibility,'hidden',`${width}/${theme}: standalone .au-hid empty .au-tok must be visibility:hidden`);
   assert(rightAlign.hidTokWidth>=34,`${width}/${theme}: standalone .au-hid empty .au-tok width expected >= 34px, got ${rightAlign.hidTokWidth}px`);
   assert(Math.abs(rightAlign.hidTokWidth-rightAlign.toolTokWidth)<=1,`${width}/${theme}: .au-hid empty .au-tok width (${rightAlign.hidTokWidth}) vs tool .au-tok width (${rightAlign.toolTokWidth}) mismatch`);
   assert(Math.abs(rightAlign.hidTokWidth-rightAlign.mailTokWidth)<=1,`${width}/${theme}: .au-hid empty .au-tok width (${rightAlign.hidTokWidth}) vs mail .au-tok width (${rightAlign.mailTokWidth}) mismatch`);

   // Exhaustive operational row alignment invariant: EVERY visible top-level
   // operational .conv-row in #convo (tools, mail, notifications, subagent rows,
   // standalone .au-hid, turn summaries, exec notices, ui lines) shares ONE exact
   // .row-icon X and ONE exact .row-content X within <= 1px, and arrows hang cleanly left.
   const alignRows=await frame.evaluate(()=>{
    const convo=document.getElementById('convo');
    const rows=[...document.querySelectorAll('#convo .conv .conv-row:not(.mh):not(.aph)')]
     .filter(el=>el.getClientRects().length>0 && !el.closest('li.au-do-child') && !el.closest('.boundary-badge'));
    return {
     overflowX:Math.round((convo.scrollWidth-convo.clientWidth)*100)/100,
     rows:rows.map(el=>{
      const icon=el.querySelector(':scope > .row-icon');
      const content=el.querySelector(':scope > .row-content');
      const arr=icon?icon.querySelector(':scope > .arr'):null;
      const ir=icon?icon.getBoundingClientRect():null;
      const cr=content?content.getBoundingClientRect():null;
      const ar=arr?arr.getBoundingClientRect():null;
      return {
       cls:el.className,
       parentCls:el.parentElement?el.parentElement.className:'',
       iconLeft:ir?Math.round(ir.left*100)/100:NaN,
       contentLeft:cr?Math.round(cr.left*100)/100:NaN,
       arrRight:ar?Math.round(ar.right*100)/100:NaN,
       hasArr:!!arr
      };
     })
    };
   });
   assert(alignRows.overflowX<=1,`${width}/${theme}: #convo horizontal overflow ${alignRows.overflowX}px`);
   assert(alignRows.rows.length>=5,`${width}/${theme}: expected >= 5 visible operational rows, got ${alignRows.rows.length}`);
   const refIconLeft=alignRows.rows[0].iconLeft;
   const refContentLeft=alignRows.rows[0].contentLeft;
   for(const r of alignRows.rows) {
    assert(Math.abs(r.iconLeft-refIconLeft)<=1,`${width}/${theme}: iconLeft mismatch (${r.iconLeft} vs ${refIconLeft}) on ${r.parentCls} > ${r.cls}`);
    assert(Math.abs(r.contentLeft-refContentLeft)<=1,`${width}/${theme}: contentLeft mismatch (${r.contentLeft} vs ${refContentLeft}) on ${r.parentCls} > ${r.cls}`);
    if(r.hasArr) assert(r.arrRight<=r.iconLeft+0.5,`${width}/${theme}: arrow overlaps icon (${r.arrRight} vs ${r.iconLeft}) on ${r.parentCls} > ${r.cls}`);
   }
   const capture=async name=>{
    if (!shots) return;
    fs.mkdirSync(shots,{recursive:true});
    const box=frame.locator('#convo');
    const dims=await box.evaluate(el=>({height:el.clientHeight,total:el.scrollHeight,top:el.scrollTop}));
    for(let top=0,index=0;top<dims.total;top+=Math.max(1,Math.floor(dims.height*.8)),index++) {
     await box.evaluate((el,top)=>el.scrollTop=top,top);
     await box.screenshot({path:path.join(shots,`${width}-${theme}-${name}-${index}.png`),animations:'disabled'});
    }
    await box.evaluate((el,top)=>el.scrollTop=top,dims.top);
   };
   const pending=frame.locator('.apcard').first();
   await pending.waitFor({timeout:5000});
   await capture('pending');
   await pending.locator('button.allow').click({timeout:5000});
   await frame.locator('.apanswered').waitFor({timeout:5000});
   assert.equal(await frame.locator('.apanswered').count(),1,'answered approval is one trace');
   await frame.locator('.apanswered > .conv-audit-items [data-event-id="grammar-approval"]').waitFor({state:'attached',timeout:5000});
   const call=frame.locator('.au-call-details').filter({has:frame.locator('[data-call="grammar-call"]')}).first();
   await call.locator('summary .au-tool').click();
   await frame.locator('.au-win').first().waitFor({timeout:5000});
   if(shots) await frame.locator('.au-win').first().screenshot({path:path.join(shots,`${width}-${theme}-audit-inspector.png`),animations:'disabled'});
   await capture('inspector');
   await page.keyboard.press('Escape');
   await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);

   // Clicking or activating a compaction boundary capsule never expands inline audit items;
   // it opens the Audit UI directly on the out tab displaying the compaction checkpoint output.
   const compBadge=frame.locator('details[data-audit-owner="compaction"][data-has-audit]:not(.fail)').first();
   await compBadge.waitFor({timeout:5000});
   assert.equal(await compBadge.evaluate(el=>el.open),false,'compaction badge starts closed');
   assert.equal(await compBadge.locator('> .conv-audit-items').isVisible(),false,'compaction inline audit items stay hidden');
   const compVisual=await compBadge.locator('> summary').evaluate(el=>({
    cursor:getComputedStyle(el).cursor,
    afterContent:getComputedStyle(el,'::after').content
   }));
   assert.equal(compVisual.cursor,'pointer','compaction badge with audit shows pointer cursor');
   assert.ok(!compVisual.afterContent.includes('›'),'compaction badge does not show rotating disclosure chevron');
   await compBadge.locator('> summary').click();
   await frame.locator('.au-win').first().waitFor({timeout:5000});
   await frame.waitForFunction(()=>document.querySelector('.au-win .au-tab[aria-selected="true"]')?.getAttribute('data-au-tab')==='out');
   await frame.waitForFunction(()=>document.querySelector('.au-win .au-panel')?.textContent.includes('fixture result'));
   assert.equal(await compBadge.evaluate(el=>el.open),false,'clicking compaction badge never expands inline details');
   assert.equal(await compBadge.locator('> .conv-audit-items').isVisible(),false,'compaction inline audit items remain hidden after click');
   assert.equal(await compBadge.evaluate(el=>el.classList.contains('au-sel')),true,'compaction badge highlights with .au-sel while open in audit UI');
   await page.keyboard.press('Escape');
   await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);
   assert.equal(await compBadge.evaluate(el=>el.classList.contains('au-sel')),false,'closing audit UI clears .au-sel from compaction badge');

   // Keyboard Enter and Space on compaction badge summary also open Audit UI directly without expanding inline.
   for(const key of ['Enter','Space']) {
    await compBadge.locator('> summary').focus();
    await page.keyboard.press(key);
    await frame.locator('.au-win').first().waitFor({timeout:5000});
    await frame.waitForFunction(()=>document.querySelector('.au-win .au-tab[aria-selected="true"]')?.getAttribute('data-au-tab')==='out');
    assert.equal(await compBadge.evaluate(el=>el.open),false,key+' on compaction badge never expands inline details');
    await page.keyboard.press('Escape');
    await frame.waitForFunction(()=>document.querySelectorAll('.au-win').length===0);
   }

   await capture('conversation');
   if (shots) {
    const rows=frame.locator('.centries > [data-entry], .centries > .au-sysrow, .apcard');
    for(let i=0;i<await rows.count();i++) {
     const row=rows.nth(i);
     if(!await row.isVisible()) continue;
     await row.screenshot({path:path.join(shots,`${width}-${theme}-row-${String(i).padStart(2,'0')}.png`),animations:'disabled'});
    }
    fs.writeFileSync(path.join(shots,`${width}-${theme}-rows.json`),JSON.stringify(await rows.evaluateAll(rows=>rows.map((el,index)=>({index,classes:el.className,at:el.dataset.at,text:(el.querySelector('summary')||el).textContent.trim().slice(0,300)}))),null,2));
    // Show owning traces in their real expansions as well as the overview.
    await frame.locator('.centries details').evaluateAll(rows=>rows.forEach(row=>row.open=true));
    await capture('expanded');
   }
   for(const name of ['compacting','retry']) {
    await frame.locator('#r-convlive').evaluate((el,html)=>el.innerHTML=html,live[name]);
    assert(await frame.locator('#r-convlive .boundary-badge').count()>0,name+' uses boundary badge');
    if(name==='compacting') {
     const liveComp=frame.locator('#r-convlive details[data-audit-owner="compaction"]').first();
     assert.equal(await liveComp.locator('> summary').evaluate(el=>getComputedStyle(el).cursor),'default','compaction badge without audit uses default cursor');
     await liveComp.locator('> summary').click();
     assert.equal(await liveComp.evaluate(el=>el.open),false,'clicking compaction badge without audit is a clean no-op');
     assert.equal(await frame.locator('.au-win').count(),0,'clicking compaction badge without audit opens no audit window');
    }
    await capture(name);
    await frame.locator('#r-convlive details').evaluateAll(rows=>rows.forEach(row=>row.open=true));
    await capture(name+'-expanded');
   }
   await frame.locator('#r-convlive').evaluate(el=>el.replaceChildren());
   await frame.evaluate(()=>document.dispatchEvent(new CustomEvent('ws-entries-merged')));
   assert.equal(await frame.locator('.boundary-badge.retry').count(),0,'recovered retry badge disappears');
   assert.deepEqual(errors,[],`${width}/${theme} browser errors`);
   console.log(JSON.stringify({width,theme,rows:count,shots:!!shots}));
   if(shots) {
    const reference=await context.newPage();
    await reference.setContent(fs.readFileSync(path.resolve(__dirname,'../../../../ai-docs/assets/mockups/261123/convo-row-grammar/convo-row-grammar.html'),'utf8'));
    await reference.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
    await reference.locator('.crg-col').nth(1).screenshot({path:path.join(shots,`${width}-${theme}-reference.png`),animations:'disabled'});
    const cases=reference.locator('.crg-case > .crg-pane.n');
    for(let i=0;i<await cases.count();i++) await cases.nth(i).screenshot({path:path.join(shots,`${width}-${theme}-reference-case-${i}.png`),animations:'disabled'});
   }
   await context.close();
  }
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1);});
