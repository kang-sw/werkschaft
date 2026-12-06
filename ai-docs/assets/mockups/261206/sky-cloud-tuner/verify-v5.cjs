const {chromium}=require(process.env.SKY_PLAYWRIGHT || 'playwright');
const fs=require('fs'),http=require('http'),path=require('path'),crypto=require('crypto');
(async()=>{const root=__dirname, dir='/tmp/sky-tuner-v5';fs.mkdirSync(dir,{recursive:true});
const server=http.createServer((req,res)=>{try{const p=path.join(root,req.url==='/'?'index.html':req.url);res.setHeader('Content-Type',/\.m?js$/.test(p)?'application/javascript':p.endsWith('.css')?'text/css':'text/html');res.end(fs.readFileSync(p));}catch{res.statusCode=404;res.end();}}).listen(0,'127.0.0.1');
const browser=await chromium.launch({headless:true,args:['--enable-webgl','--use-angle=swiftshader','--enable-unsafe-swiftshader']});const page=await browser.newPage({viewport:{width:1400,height:1000}});const errors={consoleErrors:[],pageErrors:[],requestErrors:[]},r=[];let deliberate=false;page.on('console',m=>{console.log(m.type(),m.text());if(m.type()==='error'&&!deliberate)(errors.consoleErrors.push(m.text()),console.log(m.text()))});page.on('pageerror',e=>(errors.pageErrors.push(e.message),console.log(e.message)));page.on('requestfailed',e=>errors.requestErrors.push(e.url()));page.on('response',e=>{if(e.status()>=400)errors.requestErrors.push(e.url())});
await page.addInitScript(()=>{const p=WebGL2RenderingContext.prototype,old=p.compileShader;p.compileShader=function(s){old.call(this,s);if(!this.getShaderParameter(s,this.COMPILE_STATUS))console.error(this.getShaderInfoLog(s));};});await page.goto('http://127.0.0.1:'+server.address().port);await page.waitForTimeout(3000);console.log(await page.locator('#telemetry').textContent());console.log(await page.evaluate(()=>window.tunerHost?.getStats()));await page.waitForFunction(()=>window.tunerHost?.isReady(),null,{timeout:3000});

async function snap(id,name,coverage=1,pitch=10,weather='overcast'){
 await page.evaluate(({id,coverage,pitch,weather})=>{tunerScenario({weather,coverage,pitch,wind:0,elevation:coverage===.42?10:65,azimuth:coverage===.42?-75:0,hour:coverage===.42?17.5:12});document.getElementById(id).click();},{id,coverage,pitch,weather});
 await page.waitForTimeout(400);
 const data=await page.evaluate(()=>({pixels:skyTuner.fingerprint(),bakeMs:skyTuner.bakeMs}));
 const png=await page.locator('canvas').screenshot();data.hash=crypto.createHash('sha256').update(png).digest('hex');data.name=name;
 if(name)await page.screenshot({path:dir+'/'+name+'.png'});r.push(data);
}

await snap('tuned','01-overcast-horizon-v4',.88,8);
await snap('v5','02-overcast-horizon-v5',.88,8);
await snap('v5','03-overcast-max-daylight-v5',1,8);
await snap('tuned','04-clear-cirrus-v4',.05,35,'clear');
await snap('v5','05-clear-cirrus-v5',.05,35,'clear');
await snap('v5','06-overcast-zenith-v5',1,82);
await snap('v5','07-lowcov-golden-v5',.42,12,'partly_cloudy');
await page.locator('body').click({position:{x:5,y:5}});
await page.keyboard.down('Space');
r.push({hold:await page.evaluate(()=>skyTune.baseline)});
await page.keyboard.up('Space');
r.push({release:await page.evaluate(()=>skyTune.baseline)});
await page.locator('#drawer').evaluate(e=>e.open=true); await page.locator('#compile').click();
r.push({compile:await page.locator('#diagnostic').textContent()});
await snap('v5',null,.05,35,'clear');
for(const [key,value] of [['cirrusAmount',4],['cirrusSparsity',0],['cirrusSparsity',1]]) {
 await page.evaluate(({key,value})=>{let e=document.getElementById(key);e.value=value;e.dispatchEvent(new Event('input'));},{key,value});
 await page.waitForTimeout(200);
 const png=await page.locator('canvas').screenshot();
 r.push({slider:key,value,pixels:await page.evaluate(()=>skyTuner.fingerprint()),imageHash:crypto.createHash('sha256').update(png).digest('hex')});
}
const overlap=await page.evaluate(()=>{let found=[];for(const parent of document.querySelectorAll('.control label,.key,.sectionhead,.hud,.seed-tools,.scenario-actions')){const els=[...parent.children].filter(e=>e.getBoundingClientRect().width);for(let i=0;i<els.length;i++)for(let j=i+1;j<els.length;j++){const a=els[i].getBoundingClientRect(),b=els[j].getBoundingClientRect();if(Math.min(a.right,b.right)>Math.max(a.left,b.left)+1&&Math.min(a.bottom,b.bottom)>Math.max(a.top,b.top)+1)found.push(parent.className);}}return found;});
const output={results:r,errors,overlap};fs.writeFileSync(dir+'/results.json',JSON.stringify(output,null,2));console.log(JSON.stringify(output,null,2));await browser.close();server.close();})().catch(e=>{console.error(e);process.exit(1)});