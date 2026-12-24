
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const assets = path.join(__dirname, '../assets');
const shared = path.join(__dirname, '../../wswhiteboard/assets');
const asset = name => fs.readFileSync(path.join(assets, name), 'utf8');
const common = name => fs.readFileSync(path.join(shared, name), 'utf8');
const card = (key, at, stale = true) => `<article class="wbeffects wbupdate" data-entry="${key}" data-at="${at}"${stale ? ' data-wb-cont="1" data-wb-cont-next="1"' : ''}><section class="wbupdate-topic" data-wb-topic="topic-a"><div class="wbupdate-bar"><span class="wbupdate-head"><time data-ms="${Date.parse(at)}">clock</time></span><b>Topic A</b><button class="wbupdate-mention">@</button></div><div class="wbupdate-rows"><div class="wbupdate-row">Entry ${key} — original body and jump <a data-wb-jump="e1" href="#e1">e1</a></div></div></section></article>`;

test('continuation first visible paint, local dates, timestamps and flush geometry', async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const timezoneId of ['America/Los_Angeles', 'Asia/Tokyo']) {
      for (const compact of [false, true]) for (const theme of ['dark', 'light']) {
        const context = await browser.newContext({ timezoneId, viewport: { width: 900, height: 800 } });
        applyDefaultTimeouts(context);
        const page = await context.newPage();
        const errors = [];
        page.on('pageerror', error => errors.push(error.message));
        const midnight = timezoneId === 'Asia/Tokyo' ? '2026-12-22T15:00:00Z' : '2026-12-22T08:00:00Z';
        const at = offset => new Date(Date.parse(midnight) + offset).toISOString();
        const css = common('page.css') + readAssetSource('wsdashboard', 'dashboard-conversation.css') + readAssetSource('wsdashboard', 'dashboard-conv-trace.css') + asset('dashboard-compact.css');
        const setup = `
          var doc=document,root=document.documentElement,convo=document.getElementById("convo");
          var wsI18n={lang:"en"};
          function $(id){return document.getElementById(id)}
          function region(name){return name==="entries"?document.getElementById("entries"):null}
          function q(selector,scope){return Array.from((scope||document).querySelectorAll(selector))}
          function onSessionReset(){}
          function onSessionBoot(){}
          function restoreOpen(){}
          function fmtTimes(){}
          function sweepOutImgs(){}
          function mermaid(){}
          function math(){}
          function wsT(key){return key}
          function visible(el){return !!el}
          var ConvoScroll={plannedTop:function(){return convo.scrollTop},captureAnchor:function(){return null},restoreAnchor:function(){}};
          window.samples=[];
          function sample(){
            var box=document.querySelector(".centries");
            var rows=Array.from(box.children);
            if(getComputedStyle(box).visibility!=="hidden") window.samples.push(rows.map(function(row){
              return {key:row.dataset.entry,cont:row.dataset.wbCont==="1",date:!!row.dataset.dateSep};
            }));
            if(!window.samples.length) requestAnimationFrame(sample);
          }
          requestAnimationFrame(sample);
        `;
        const script = setup + common('layout-phase.js') + common('residency-ledger.js') + asset('dashboard-time-format.js') + asset('generated/conv-date-separator-classic.mjs') + readAssetSource('wsdashboard', 'dashboard-conversation.js') + `
          window.continuationAPI={mergeEntries,convoDatePlan,convoDateApply,convoWBPut,convoResidencyClear,queueConvoResidency,entriesBox,frag};
        `;
        await page.setContent(`<!doctype html><html data-theme="${theme}"${compact ? ' data-compact="1"' : ''}><head><style>${css} #convo{height:700px;overflow:auto} body{margin:0}</style></head><body><main id="convo"><div id="entries"><div class="conv centries" data-wb-init="1">${card('01',at(-60000))}${card('02',at(60000))}${card('03',at(120000))}<article class="wbeffects wbupdate" data-entry="04"><div class="wbupdate-head"><time data-ms="1">fallback clock</time></div></article></div></div></main><script>${script.replace(/<\/script/gi,'<\\/script')}</script></body></html>`);
        await page.waitForFunction(() => window.samples.length > 0);
        const normClip = value => value.replace(/inset\(([^)]+)\)/, (_, inner) => {
          const parts = inner.trim().split(/\s+/);
          if (parts.length === 1) return `inset(${parts[0]} ${parts[0]} ${parts[0]} ${parts[0]})`;
          if (parts.length === 2) return `inset(${parts[0]} ${parts[1]} ${parts[0]} ${parts[1]})`;
          if (parts.length === 3) return `inset(${parts[0]} ${parts[1]} ${parts[2]} ${parts[1]})`;
          return `inset(${parts.join(' ')})`;
        });
        const metrics = await page.evaluate(() => {
          const cards = Array.from(document.querySelectorAll('.centries > .wbupdate'));
          const t0=cards[0].querySelector('.wbupdate-topic'),a=cards[1].querySelector('.wbupdate-topic'),b=cards[2].querySelector('.wbupdate-topic');
          const r0=t0.querySelector('.wbupdate-rows'),ra=a.querySelector('.wbupdate-rows'),rb=b.querySelector('.wbupdate-rows');
          const originalTimes=cards.slice(0,3).map(card=>({at:card.dataset.at,ms:card.querySelector('time').dataset.ms,visible:!!card.querySelector('time').getClientRects().length}));
          return {
            first:window.samples[0],gap:b.getBoundingClientRect().top-a.getBoundingClientRect().bottom,
            rowGap:rb.querySelector('.wbupdate-row').getBoundingClientRect().top-ra.querySelector('.wbupdate-row').getBoundingClientRect().bottom,
            leading:getComputedStyle(b).borderTopLeftRadius,trailing:getComputedStyle(a).borderBottomLeftRadius,
            header:getComputedStyle(cards[2].querySelector('.wbupdate-bar')).display,
            standaloneClip:getComputedStyle(t0).clipPath,
            preClip:getComputedStyle(a).clipPath,
            succClip:getComputedStyle(b).clipPath,
            standaloneShadow:getComputedStyle(t0).boxShadow,
            preShadow:getComputedStyle(a).boxShadow,
            succShadow:getComputedStyle(b).boxShadow,
            standalonePad:{top:getComputedStyle(r0).paddingTop,bottom:getComputedStyle(r0).paddingBottom},
            prePad:{top:getComputedStyle(ra).paddingTop,bottom:getComputedStyle(ra).paddingBottom},
            succPad:{top:getComputedStyle(rb).paddingTop,bottom:getComputedStyle(rb).paddingBottom},
            effectNotes:cards.slice(0,3).reduce((n,c)=>n+c.querySelectorAll('.wbeffect-note').length,0),
            fallback:!!cards[3].querySelector('time').getClientRects().length,
            originalTimes,keys:cards.map(card=>card.dataset.entry),
          };
        });
        const label=`${timezoneId}/${compact}/${theme}`;
        assert.deepEqual(metrics.first.slice(0,3).map(row=>row.cont),[false,false,true],`${label}: first visible paint`);
        assert.deepEqual(metrics.first.slice(0,3).map(row=>row.date),[true,true,false]);
        assert.equal(metrics.gap,0,`${label}: seam is flush`);
        assert(Math.abs(metrics.rowGap-5)<=0.5,`${label}: 2-card seam row rhythm is 5px (got ${metrics.rowGap})`);
        assert.equal(metrics.leading,'0px'); assert.equal(metrics.trailing,'0px');
        assert.equal(metrics.header,'none');
        assert.equal(metrics.standaloneClip,'none',`${label}: standalone card keeps unclipped shadow`);
        assert.equal(normClip(metrics.preClip),'inset(-12px -12px 0px -12px)',`${label}: predecessor clips bottom shadow only`);
        assert.equal(normClip(metrics.succClip),'inset(0px -12px -12px -12px)',`${label}: successor clips top shadow only`);
        assert.notEqual(metrics.standaloneShadow,'none',`${label}: standalone outer shadow preserved`);
        assert.notEqual(metrics.preShadow,'none',`${label}: predecessor outer shadow preserved`);
        assert.notEqual(metrics.succShadow,'none',`${label}: successor outer shadow preserved`);
        assert.equal(metrics.prePad.bottom,'0px',`${label}: predecessor seam padding-bottom is 0px`);
        assert.equal(metrics.succPad.top,'5px',`${label}: successor seam padding-top is 5px`);
        assert.equal(metrics.prePad.top,metrics.standalonePad.top,`${label}: predecessor outer padding-top preserved`);
        assert.equal(metrics.succPad.bottom,metrics.standalonePad.bottom,`${label}: successor outer padding-bottom preserved`);
        assert.equal(metrics.effectNotes,0,`${label}: synthetic continuation run has no .wbeffect-note (template proof lives in Go test)`);
        assert.equal(metrics.fallback,true,'no-topic fallback clock remains visible');
        assert.deepEqual(metrics.keys,['01','02','03','04']);
        for(const time of metrics.originalTimes){assert.equal(Number(time.ms),Date.parse(time.at));assert.equal(time.visible,false);}
        // Same-day live insertion and history prepend repair mounted originals.
        await page.evaluate(({before,after})=>{
          const api=window.continuationAPI,box=api.entriesBox();
          api.mergeEntries(box,api.frag(before+after));
        },{before:card('00',at(-120000)),after:card('035',at(180000))});
        await page.waitForFunction(()=>document.querySelector('[data-entry="035"]').dataset.wbCont==='1');
        assert.equal(await page.locator('[data-entry="01"]').getAttribute('data-wb-cont'),'1');
        assert.equal(await page.locator('[data-entry="02"]').getAttribute('data-wb-cont'),null);
        assert.equal(await page.locator('.centries > [data-entry]').count(),6);
        const triple = await page.evaluate(() => {
          const cards=['02','03','035'].map(k=>document.querySelector(`[data-entry="${k}"]`));
          const topics=cards.map(c=>c.querySelector('.wbupdate-topic'));
          const rows=topics.map(t=>t.querySelector('.wbupdate-rows'));
          return {
            flags:cards.map(c=>({cont:c.dataset.wbCont||'',next:c.dataset.wbContNext||''})),
            clips:topics.map(t=>getComputedStyle(t).clipPath),
            shadows:topics.map(t=>getComputedStyle(t).boxShadow),
            pads:rows.map(r=>({top:getComputedStyle(r).paddingTop,bottom:getComputedStyle(r).paddingBottom})),
            gaps:[
              rows[1].querySelector('.wbupdate-row').getBoundingClientRect().top-rows[0].querySelector('.wbupdate-row').getBoundingClientRect().bottom,
              rows[2].querySelector('.wbupdate-row').getBoundingClientRect().top-rows[1].querySelector('.wbupdate-row').getBoundingClientRect().bottom,
            ],
          };
        });
        assert.deepEqual(triple.flags,[{cont:'',next:'1'},{cont:'1',next:'1'},{cont:'1',next:''}],`${label}: 3-card flags`);
        assert.deepEqual(triple.clips.map(normClip),['inset(-12px -12px 0px -12px)','inset(0px -12px 0px -12px)','inset(0px -12px -12px -12px)'],`${label}: 3-card clip-path`);
        assert(triple.shadows.every(s=>s!=='none'),`${label}: 3-card outer shadows preserved`);
        assert.equal(triple.pads[0].bottom,'0px',`${label}: 3-card head padding-bottom`);
        assert.equal(triple.pads[1].top,'5px',`${label}: 3-card middle padding-top`);
        assert.equal(triple.pads[1].bottom,'0px',`${label}: 3-card middle padding-bottom`);
        assert.equal(triple.pads[2].top,'5px',`${label}: 3-card tail padding-top`);
        assert(triple.gaps.every(g=>Math.abs(g-5)<=0.5),`${label}: 3-card row rhythm is 5px (${JSON.stringify(triple.gaps)})`);
        const seamBridge = await page.evaluate(() => {
          const cards=['02','03'].map(k=>document.querySelector(`[data-entry="${k}"]`));
          return cards.map(c=>{
            const after=getComputedStyle(c,'::after');
            return {pos:getComputedStyle(c).position,content:after.content,height:after.height,bottom:after.bottom,bg:after.backgroundColor,cardBg:getComputedStyle(c.querySelector('.wbupdate-topic')).backgroundColor};
          });
        });
        assert(seamBridge.every(b=>b.pos==='relative'&&b.content!=='none'&&b.height==='2px'&&b.bottom==='-1px'&&b.bg===b.cardBg),`${label}: seam bridge covers fractional clip-path rounding gap (${JSON.stringify(seamBridge)})`);
        const seamBuf = await page.locator('.centries').screenshot();
        const seamDiff = await page.evaluate(async ({src, yRanges, x}) => {
          const img = new Image(); img.src = 'data:image/png;base64,' + src; await img.decode();
          const c = document.createElement('canvas'); c.width = img.width; c.height = img.height;
          const ctx = c.getContext('2d'); ctx.drawImage(img, 0, 0);
          const bg = ctx.getImageData(x, yRanges[0].sampleY, 1, 1).data;
          let maxDiff = 0;
          for (const range of yRanges) {
            for (let y = range.start; y <= range.end; y++) {
              const d = ctx.getImageData(x, y, 1, 1).data;
              const diff = Math.max(Math.abs(d[0]-bg[0]), Math.abs(d[1]-bg[1]), Math.abs(d[2]-bg[2]));
              if (diff > maxDiff) maxDiff = diff;
            }
          }
          return maxDiff;
        }, await page.evaluate(() => {
          const box = document.querySelector('.centries').getBoundingClientRect();
          const t02 = document.querySelector('[data-entry="02"] > .wbupdate-topic').getBoundingClientRect();
          const t03 = document.querySelector('[data-entry="03"] > .wbupdate-topic').getBoundingClientRect();
          const dpr = window.devicePixelRatio || 1;
          return {
            src: '',
            x: Math.round((t02.right - 20 - box.left) * dpr),
            yRanges: [
              { sampleY: Math.round((t02.bottom - 6 - box.top) * dpr), start: Math.round((t02.bottom - 3 - box.top) * dpr), end: Math.round((t02.bottom + 3 - box.top) * dpr) },
              { sampleY: Math.round((t03.bottom - 6 - box.top) * dpr), start: Math.round((t03.bottom - 3 - box.top) * dpr), end: Math.round((t03.bottom + 3 - box.top) * dpr) },
            ],
          };
        }).then(meta => ({ ...meta, src: seamBuf.toString('base64') })));
        assert(seamDiff <= 1, `${label}: 3-card seams have no hairline or shadow bleed (maxDiff=${seamDiff})`);
        if(timezoneId==='America/Los_Angeles'&&theme==='dark'){
          // Exercise real layout, not VM fixture heights: breaking a seam at
          // eviction adds a leading margin and must preserve the reading row.
          await page.evaluate(html=>{
            const api=window.continuationAPI,box=api.entriesBox();
            api.convoResidencyClear(box);
            window.wsResidencyLedger.configure({convoEntries:150});
            box.innerHTML=html; box.setAttribute('data-wb-init','1');
            document.getElementById('convo').scrollTop=0;
            api.queueConvoResidency(box);
          },Array.from({length:40},(_,i)=>card(String(i+50),at(60000))).join(''));
          await page.waitForFunction(()=>!document.querySelector('.centries').hasAttribute('data-wb-init'));
          await page.evaluate(()=>{
            const api=window.continuationAPI,box=api.entriesBox(),pane=document.getElementById('convo');
            const release=window.wsLayoutScheduler.holdFrames();
            pane.scrollTop=500;
            const top=pane.getBoundingClientRect().top;
            const anchor=Array.from(box.children).find(row=>row.getBoundingClientRect().bottom>top);
            window.readingAnchor={key:anchor.dataset.entry,top:anchor.querySelector(".wbupdate-rows").getBoundingClientRect().top};
            window.wsResidencyLedger.configure({convoEntries:4});
            api.queueConvoResidency(box);
            release();
          });
          await page.waitForFunction(()=>{
            const pending=window.wsLayoutScheduler.pending();
            return document.querySelector('[data-convo-spacer]')&&!pending.reads&&!pending.writes&&!pending.frame;
          });
          const anchor=await page.evaluate(()=>{
            const saved=window.readingAnchor,row=document.querySelector('[data-entry="'+saved.key+'"]');
            const broken=Array.from(document.querySelectorAll('.centries > .wbupdate')).filter(row=>row.previousElementSibling?.hasAttribute('data-convo-spacer'));
            return {delta:row.querySelector(".wbupdate-rows").getBoundingClientRect().top-saved.top,broken:broken.map(row=>({cont:row.dataset.wbCont||'',date:row.hasAttribute('data-date-sep')})),spacers:document.querySelectorAll('[data-convo-spacer]').length};
          });
          assert(Math.abs(anchor.delta)<=1,JSON.stringify({compact,anchor}));
          assert(anchor.spacers>0);
          assert(anchor.broken.every(row=>row.cont===''),'spacer resets the leading seam');
          assert(anchor.broken.every(row=>row.date),'first surviving same-day card owns the date header');
          console.log(JSON.stringify({compact,evictionAnchorDelta:anchor.delta,spacers:anchor.spacers}));
          // Restore needs available residency capacity; the preceding cap deliberately
          // exhausts automatic expansion while all on-screen rows stay protected.
          await page.evaluate(()=>{
            window.wsResidencyLedger.configure({convoEntries:150});
            document.getElementById('convo').scrollTop=0;
            window.continuationAPI.queueConvoResidency();
          });
          await page.waitForFunction(()=>{const row=document.querySelector('[data-entry="50"]');return row&&!row.hasAttribute('data-convo-spacer');});
          const restored=await page.evaluate(()=>{
            const rows=Array.from(document.querySelectorAll('.centries > .wbupdate'));
            return rows.filter(row=>row.previousElementSibling?.classList.contains('wbupdate')).map(row=>({cont:row.dataset.wbCont==='1',date:row.hasAttribute('data-date-sep')}));
          });
          assert(restored.every(row=>row.cont===!row.date),'restore repairs existing successor');
        }
        assert.deepEqual(errors,[]);
        console.log(JSON.stringify({timezoneId,compact,theme,first:metrics.first,gap:metrics.gap}));
        await context.close();
      }
    }
  } finally { await browser.close(); }
});
