import {launch,openChapter,enter,advance,chapters,qa,record} from './stage2.mjs';
import {writeFileSync} from 'node:fs';
import {join} from 'node:path';
import assert from 'node:assert/strict';
const browser=await launch(), risk=new Map(),marks=[];
try{
 for(const rows of chapters){
  const first=rows[0].step;
  const {ctx,p,raster,errors}=await openChapter(browser,first);
  if(process.argv.includes('--preview'))await p.addStyleTag({content:'#s06-just-ask-finale .nl6 span{white-space:nowrap}'});
  for(const row of rows){
    const start=await enter(p,row,first);
    await advance(p,row,start,row.frameCount-1);
    const found=await p.evaluate(()=>{
      const result=[];
      for(const e of document.querySelectorAll('.mg-scene.is-active *')){
        if(!e.clientWidth || !e.clientHeight || e.tagName==='svg')continue;
        const direct=[...e.childNodes].filter(n=>n.nodeType===3&&/[\u3400-\u9fff]/.test(n.textContent));
        if(!direct.length)continue;
        const box=e.getBoundingClientRect();
        if(box.right<=0||box.left>=1280||box.bottom<=0||box.top>=720||box.width<10||getComputedStyle(e).visibility!=='visible')continue;
        let visible=true;
        for(let a=e;a;a=a.parentElement)if(+getComputedStyle(a).opacity<.3){visible=false;break;}
        if(!visible)continue;
        for(const n of direct){
          const r=document.createRange();r.selectNodeContents(n);
          const b=r.getBoundingClientRect();
          if(b.top<box.top-4||b.bottom>box.bottom+4||b.left<box.left-4||b.right>box.right+4)
            result.push({id:e.id||e.className,txt:n.textContent.slice(0,55),dx:Math.round(b.width-box.width),dy:Math.round(b.height-box.height)});
        }
      }
      return result;
    });
    for(const info of found)if(!risk.has(info.txt))risk.set(info.txt,{step:row.step,...info});
    if(row.step===68){
      const badge=await p.evaluate(()=>{
        const e=document.querySelector('.nl6 span'),r=document.createRange();r.selectNodeContents(e);
        return {w:e.clientWidth,h:e.clientHeight,sh:e.scrollHeight,lines:r.getClientRects().length,text:e.textContent};
      });
      marks.push(badge);
      writeFileSync(join(qa,'badge-check.png'),await raster());
    }
  }
  await ctx.close();assert.deepEqual(errors,[]);
 }
}finally{await browser.close();}
console.log(marks,risk.size,[...risk.values()].slice(0,30));
record('layout-audit',{marks,risk:[...risk.values()]});
assert(marks[0].lines===1&&marks[0].text==='现在'&&marks[0].sh<=marks[0].h);
