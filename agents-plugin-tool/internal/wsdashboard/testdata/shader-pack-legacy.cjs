// Run twice from the same checkout: historical sources, then restored HEAD.
// Raw captures live outside Git; exact differences are retained in the report.
const fs = require('node:fs/promises');
const path = require('node:path');
const assert = require('node:assert/strict');

module.exports = async function legacy(page, dir, mode) {
  const results = [];
  await page.emulateMedia({ reducedMotion: 'reduce' });
  for (const scene of ['ocean','cloud','meadow','city','forest','earth','colosseum','moraine']) {
    for (const [w,h] of [[335,335],[500,320],[360,720]]) {
      await page.evaluate(async ({scene,w,h}) => {
        window.legacyHandle?.dispose();
        document.getElementById('pixel-list')?.remove();
        const list = document.createElement('div'); list.id='pixel-list';
        list.style.cssText='position:fixed;left:600px;top:30px;width:'+w+'px;height:'+h+'px;overflow:hidden;z-index:999999';
        const bay = document.createElement('div');
        bay.style.cssText='width:'+w+'px;height:'+h+'px;position:relative';
        const canvas = document.createElement('canvas'); canvas.id='legacy-pixels';
        canvas.style.cssText='width:100%;height:100%'; bay.append(canvas); list.append(bay); document.body.append(list);
        const opts = {bay,canvas,fallback(v){if(v) throw Error('legacy fallback '+scene);},isIdle:()=>true,activity(){},mode:'scene-front'};
        if (['colosseum','moraine'].includes(scene)) {
          const urls=wsCompanionSceneModules;
          const [m,runtime] = await Promise.all([import(urls.engine),WsCompanion.vrmExprInternals.loadVrmRuntime()]);
          opts.THREE=runtime.THREE; opts.loadScene=id=>import(urls[id]);
          legacyHandle=await m.mount(opts,{scene,tod:'day',quality:'low',view:'window',mode:'scene-front'});
        } else legacyHandle=(await import(wsCompanionStageWindow)).mount(opts,scene);
        legacyHandle.bind(list); legacyHandle.refresh(true);
      },{scene,w,h});
      await page.waitForFunction(({w,h})=>{
        const c=document.getElementById('legacy-pixels');
        return c.width===w && c.height===h && (c.__wsCompanionStageStats?.frames>0 || legacyHandle.debugState?.().frames>0);
      },{w,h},{timeout:60000});
      // Frozen reduced-motion frames allow the tiled sky to converge without
      // moving its simulation clock. Compare two full bake sweeps.
      await page.evaluate(async () => {
        for(let i=0;i<160;i++) { legacyHandle.refresh(true); await new Promise(requestAnimationFrame); }
      });
      const png=await page.locator('#legacy-pixels').evaluate(c=>c.toDataURL());
      const file=path.join(dir,scene+'-'+w+'x'+h+'.json');
      if(mode==='before') await fs.writeFile(file,JSON.stringify({png,w,h}));
      else {
        const before=JSON.parse(await fs.readFile(file,'utf8'));
        const max=await page.evaluate(async ({a,b})=>{
          async function read(src){const im=new Image();im.src=src;await im.decode();const c=document.createElement('canvas');c.width=im.width;c.height=im.height;
            const ctx=c.getContext('2d',{willReadFrequently:true});ctx.drawImage(im,0,0);return ctx.getImageData(0,0,c.width,c.height).data;}
          const [aa,bb]=await Promise.all([read(a),read(b)]);let max=0;
          for(let i=0;i<aa.length;i++)max=Math.max(max,Math.abs(aa[i]-bb[i]));
          return max;
        },{a:before.png,b:png});
        results.push({scene,size:w+'x'+h,max});
        console.log('Legacy T0',scene,w+'x'+h,'max channel difference',max);
      }
    }
  }
  await page.evaluate(()=>legacyHandle.dispose());
  if(mode==='after') {
    await fs.writeFile(path.join(dir,'legacy-metrics.json'),JSON.stringify(results,null,2)+'\n');
    assert.ok(results.every(r=>r.max===0),JSON.stringify(results));
  }
};
