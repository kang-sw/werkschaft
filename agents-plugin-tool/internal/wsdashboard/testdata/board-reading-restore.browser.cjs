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

for(const cancel of [false,true]) test('delayed server stub with inserted content '+(cancel?'yields to user scrolling':'restores saved entry identity'),async()=>{
 const saved={v:1,key:'t:topic-18',chain:[{id:'read-18',entry:'e18',offset:10.5,rel:150},{offset:160.5,rel:0}],savedAt:1};
 const {browser,page,errors}=await open({width:1200,height:800},30,{url:'http://anchor.test/s/a',stubs:[18],stubGrowth:473,savedReading:saved});
 try{
  assert.equal(await page.locator('#read-18').count(),0,'response is still gated');
  assert.ok(await page.evaluate(()=>window.__stubFetches>0),'restore requests the server body');
  await frames(page,8);
  assert.equal(await page.locator('#read-18').count(),0,'identity remains pending across frames');
  if(cancel){
   const box=await page.locator('#bcol').boundingBox();
   await page.mouse.move(box.x+box.width/2,box.y+box.height/2);
   await page.mouse.wheel(0,1300);
   await page.waitForFunction(()=>WsBoardScroll.state()==='READING');
  }
  await page.evaluate(()=>window.__stubOpen());
  await page.waitForFunction(()=>!document.querySelector('#topic-18').hasAttribute('data-wb-stub'));
  await frames(page,12);
  if(cancel){
   assert.notEqual(await page.evaluate(()=>__fixture.capture()?.key),saved.key,'late fill never returns to the saved card after user motion');
  }else{
   const offset=await page.evaluate(()=>__fixture.line()-document.querySelector('#read-18').getBoundingClientRect().top);
   assert.ok(Math.abs(offset-10.5)<1,'saved entry wins over stale card-relative offset: '+offset);
   await page.evaluate(()=>document.querySelector('#topic-18 .before .spacer').style.height='593px');
   await frames(page,8);
   assert.ok(await page.evaluate(()=>Math.abs(__fixture.line()-document.querySelector('#read-18').getBoundingClientRect().top-10.5)<1),'hydration landing hands off to held');
  }
  assert.deepEqual(errors,[]);
 }finally{await browser.close();}
});
