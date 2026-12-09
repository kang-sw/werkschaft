const {test}=require('node:test');
const assert=require('node:assert/strict');
const {open,frames,landed}=require('./board-scroll-update-boundary-fixture.cjs');
test('center reading survives session round trips, inserted content, reload reset and hash override',async()=>{
 const {browser,page,errors,reload}=await open({width:1200,height:800},30,{url:'http://anchor.test/s/a'});
 try{
  await landed(page,18);
  const saved=await page.evaluate(()=>{return __fixture.saveReading();});
  for(let visit=0;visit<3;visit++){
   await page.evaluate(()=>{history.replaceState(null,'','/s/b');__fixture.reset();});await frames(page,8);
   await page.evaluate(()=>{
    const fragment=__fixture.html(), pad=document.createElement('div');pad.style.height='173px';fragment.querySelector('#read-18').before(pad);
    __fixture.update(Array.from(fragment.childNodes).map(n=>n.outerHTML||n.textContent).join(''),'inserted');
    history.replaceState(null,'','/s/a');__fixture.reset();
   });await frames(page,12);
   const offset=await page.evaluate(()=>__fixture.line()-document.querySelector('#read-18').getBoundingClientRect().top);
   assert.ok(Math.abs(offset-saved.chain.find(e=>e.id==='read-18').offset)<1,'restored entry offset '+offset);
  }
  await reload();
  assert.ok(await page.locator("#read-18").count(),JSON.stringify(await page.evaluate(()=>({storage:{...sessionStorage},errors:window.__writes,html:document.querySelector("#topic-18")?.outerHTML}))));
  assert.ok(await page.evaluate(()=>Math.abs(__fixture.line()-document.querySelector('#read-18').getBoundingClientRect().top-__fixture.readingSaved().chain.find(e=>e.id==='read-18').offset)<1));
  await page.evaluate(()=>{document.querySelector('#topic-18 .before .spacer').style.height='297px';});await frames(page,12);
  assert.ok(await page.evaluate(()=>Math.abs(__fixture.line()-document.querySelector('#read-18').getBoundingClientRect().top-__fixture.readingSaved().chain.find(e=>e.id==='read-18').offset)<1),'live held anchor compensates async height');
  await page.evaluate(()=>{history.replaceState(null,'','/s/a#item-1');__fixture.reset();});await frames(page,12);
  assert.equal(await page.evaluate(()=>__fixture.restoreReading()),false);
  assert.deepEqual(errors,[]);
 }finally{await browser.close();}
});
