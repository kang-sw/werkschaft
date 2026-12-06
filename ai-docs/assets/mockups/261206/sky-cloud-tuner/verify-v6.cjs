const {chromium}=require(process.env.SKY_PLAYWRIGHT || 'playwright');
const fs=require('fs'),http=require('http'),path=require('path'),crypto=require('crypto');
(async()=>{const root=__dirname, dir='/tmp/sky-tuner-v6';fs.mkdirSync(dir,{recursive:true});
const server=http.createServer((req,res)=>{try{const p=path.join(root,req.url==='/'?'index.html':req.url);res.setHeader('Content-Type',/\.m?js$/.test(p)?'application/javascript':p.endsWith('.css')?'text/css':'text/html');res.end(fs.readFileSync(p));}catch{res.statusCode=404;res.end();}}).listen(0,'127.0.0.1');
const browser=await chromium.launch({headless:true,args:['--enable-webgl','--use-angle=swiftshader','--enable-unsafe-swiftshader']});const page=await browser.newPage({viewport:{width:1400,height:1000}});const errors={consoleErrors:[],pageErrors:[],requestErrors:[]},r=[];let deliberate=false;page.on('console',m=>{console.log(m.type(),m.text());if(m.type()==='error'&&!deliberate)(errors.consoleErrors.push(m.text()),console.log(m.text()))});page.on('pageerror',e=>(errors.pageErrors.push(e.message),console.log(e.message)));page.on('requestfailed',e=>errors.requestErrors.push(e.url()));page.on('response',e=>{if(e.status()>=400)errors.requestErrors.push(e.url())});
await page.addInitScript(()=>{const p=WebGL2RenderingContext.prototype,old=p.compileShader;p.compileShader=function(s){old.call(this,s);if(!this.getShaderParameter(s,this.COMPILE_STATUS))console.error(this.getShaderInfoLog(s));};});await page.goto('http://127.0.0.1:'+server.address().port);await page.waitForTimeout(3000);console.log(await page.locator('#telemetry').textContent());console.log(await page.evaluate(()=>window.tunerHost?.getStats()));await page.waitForFunction(()=>window.tunerHost?.isReady(),null,{timeout:3000});

async function snap(id,name,coverage=1,pitch=10,weather='overcast'){
 await page.evaluate(({id,coverage,pitch,weather})=>{tunerScenario({weather,coverage,pitch,wind:0,elevation:coverage===.22?10:65,azimuth:coverage===.22?-75:0,hour:coverage===.22?17.5:12});document.getElementById(id).click();},{id,coverage,pitch,weather});
 await page.waitForTimeout(400);
 const data=await page.evaluate(()=>({pixels:skyTuner.fingerprint(),bakeMs:skyTuner.bakeMs}));
 const png=await page.locator('canvas').screenshot();data.hash=crypto.createHash('sha256').update(png).digest('hex');data.name=name;
 if(name)await page.screenshot({path:dir+'/'+name+'.png'});r.push(data);
}

await snap('v5','01-partly-v5',.58,12,'partly_cloudy');
await snap('v6','02-partly-v6',.58,12,'partly_cloudy');
await snap('v6','03-partly-lookup45-v6',.58,45,'partly_cloudy');
await snap('v6','04-overcast-horizon-v6',1,8);
await snap('v6','05-overcast-zenith-v6',1,90);
await snap('v6','06-clear-cirrus-v6',.05,35,'clear');
await snap('v6','07-lowcov-golden-v6',.22,12,'partly_cloudy');
await page.locator('body').click({position:{x:5,y:5}});
await page.keyboard.down('Space');
r.push({hold:await page.evaluate(()=>skyTune.baseline)});
await page.keyboard.up('Space');
r.push({release:await page.evaluate(()=>skyTune.baseline)});
await page.locator('#drawer').evaluate(e=>e.open=true); await page.locator('#compile').click();
r.push({compile:await page.locator('#diagnostic').textContent()});
await snap('v6',null,.58,45,'partly_cloudy');
for(const [key,value] of [['overheadSpread',0],['overheadSpread',.95],['overheadSpread',1.5]]) {
 await page.evaluate(({key,value})=>{let e=document.getElementById(key);e.value=value;e.dispatchEvent(new Event('input'));},{key,value});
 await page.waitForTimeout(200);
 const png=await page.locator('canvas').screenshot();
 r.push({slider:key,value,pixels:await page.evaluate(()=>skyTuner.fingerprint()),imageHash:crypto.createHash('sha256').update(png).digest('hex')});
}
await page.evaluate(()=>{window.copiedParams=null;navigator.clipboard.writeText=async text=>window.copiedParams=JSON.parse(text);document.getElementById('export').click();});
r.push({exported:await page.evaluate(()=>window.copiedParams?.params.overheadSpread)});
for(const id of ['v5','tuned','v3','baseline']) {await page.evaluate(id=>document.getElementById(id).click(),id);r.push({legacy:id,spread:await page.evaluate(()=>skyTune.overheadSpread)});}
const overlap=await page.evaluate(()=>{let found=[];for(const parent of document.querySelectorAll('.control label,.key,.sectionhead,.hud,.seed-tools,.scenario-actions')){const els=[...parent.children].filter(e=>e.getBoundingClientRect().width);for(let i=0;i<els.length;i++)for(let j=i+1;j<els.length;j++){const a=els[i].getBoundingClientRect(),b=els[j].getBoundingClientRect();if(Math.min(a.right,b.right)>Math.max(a.left,b.left)+1&&Math.min(a.bottom,b.bottom)>Math.max(a.top,b.top)+1)found.push(parent.className);}}return found;});
const output={results:r,errors,overlap};fs.writeFileSync(dir+'/results.json',JSON.stringify(output,null,2));console.log(JSON.stringify(output,null,2));await browser.close();server.close();
const assert=require('assert');
assert.deepStrictEqual(errors,{consoleErrors:[],pageErrors:[],requestErrors:[]});assert.deepStrictEqual(overlap,[]);
assert(r.find(x=>x.hold)?.hold===true);assert(r.find(x=>'release' in x)?.release===false);
assert(r.find(x=>x.compile)?.compile.includes('성공'));
const sliders=r.filter(x=>x.slider);assert(new Set(sliders.map(x=>x.imageHash)).size===3);assert(new Set(sliders.map(x=>JSON.stringify(x.pixels))).size===3);
assert(r.find(x=>'exported' in x).exported===1.5);assert(r.filter(x=>x.legacy).every(x=>x.spread===0));})().catch(e=>{console.error(e);process.exit(1)});