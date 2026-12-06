'use strict';
const assert = require('node:assert/strict');
const {test} = require('node:test');
const {open, frames, landed, reading, position} = require('./board-scroll-update-boundary-fixture.cjs');
const path = require('node:path');

test('held badge and admitted headers stay still; resize deliveries never write layout', async () => {
  const f = await open({width:1440,height:900});
  const {page} = f;
  try {
    await page.evaluate(() => { document.querySelector('#topic-2 .spacer').style.height='700px'; });
    await frames(page,4);
    await landed(page, 2);
    await reading(page, '#read-2');
    await page.addScriptTag({path:path.join(__dirname,'../../wswhiteboard/assets/rail.js')});
    await frames(page, 4);
    const base = await position(page, '#read-2');
    const samples = await page.evaluate(async () => {
      const card = document.getElementById('topic-2'), head = card.querySelector('.tophead');
      window.idleHead = head;
      const rect = () => [card.getBoundingClientRect().top,head.getBoundingClientRect().top];
      const start = rect(), out = [];
      const tag = document.createElement('span');tag.className='board-hold-tag';tag.textContent='Update';
      head.querySelector('.tbar').appendChild(tag);card.classList.add('board-hold-nudge');
      for(let i=0;i<24;i++) {
        await new Promise(requestAnimationFrame);
        out.push({delta:rect().map((v,j)=>v-start[j]),transform:getComputedStyle(card).transform});
      }
      card.classList.remove('board-hold-nudge');tag.remove();
      return out;
    });
    assert.ok(samples.every(s=>s.transform==='none'&&s.delta.every(d=>d===0)),JSON.stringify(samples));
    const state = await page.evaluate(() => {
      const head=idleHead, stuck=head.classList.contains('wb-stuck'), top=head.style.getPropertyValue('--wb-rail-top');
      const fragment=__fixture.html(), next=fragment.querySelector('#topic-2');
      next.querySelector('.spacer').style.height='700px';
      next.dataset.th='idle-update';next.querySelector('.tname').textContent='Updated title';
      __fixture.update(Array.from(fragment.childNodes).map(n=>n.outerHTML||n.textContent).join(''),'idle-update');
      return {same:document.querySelector('#topic-2 .tophead')===head,stuck,after:head.classList.contains('wb-stuck'),top,nextTop:head.style.getPropertyValue('--wb-rail-top'),title:head.querySelector('.tname').textContent};
    });
    assert.equal(state.same,true);assert.equal(state.stuck,true,JSON.stringify(state));assert.equal(state.after,true);
    assert.equal(state.nextTop,state.top);assert.equal(state.title,'Updated title');
    await frames(page,4);
    assert.ok(Math.abs(await position(page,'#read-2')-base)<=1);
    const graft = await page.evaluate(() => {
      const live = document.getElementById('topic-2'), head = live.querySelector('.tophead');
      const title = head.querySelector('.tname');
      const frame = __fixture.frame('#topic-2','topic:topic-2','doc');
      const fragment = __fixture.html(), next = fragment.querySelector('#topic-2');
      next.replaceChildren(...Array.from(live.childNodes).map(n=>n.cloneNode(true)));
      next.dataset.th='idle-graft';
      __fixture.update(Array.from(fragment.childNodes).map(n=>n.outerHTML||n.textContent).join(''),'idle-graft');
      return {section:document.getElementById('topic-2')===live,head:live.querySelector('.tophead')===head,
        title:head.querySelector('.tname')===title,stuck:head.classList.contains('wb-stuck'),
        top:head.style.getPropertyValue('--wb-rail-top')};
    });
    assert.deepEqual(graft,{section:true,head:true,title:true,stuck:true,top:state.top});
    await frames(page,4);
    await page.evaluate(async () => {
      __ro.length=0;
      for(let i=0;i<12;i++) {
        document.querySelector('#topic-0 .spacer').style.height=(120+i*3)+'px';
        await new Promise(requestAnimationFrame);
      }
    });
    await frames(page,6);
    assert.ok(Math.abs(await position(page,'#read-2')-base)<=1);
    assert.equal(await page.evaluate(()=>__ro.reduce((n,e)=>n+e.writes,0)),0,'no scroll writes inside observer delivery');
    assert.deepEqual(f.errors,[]);
  } finally { await f.browser.close(); }
});
