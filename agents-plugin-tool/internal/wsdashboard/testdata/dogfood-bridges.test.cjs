const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const read=name=>fs.readFileSync(path.join(__dirname,'../assets',name),'utf8');
test('Mermaid browser feedback requires a verified board source and derives its immutable identity',()=>{
 const src=read('dashboard-frames.js');
 const start=src.indexOf('  window.addEventListener("message", function (e) {');
 const code=src.slice(start,src.indexOf('\n  });',start)+6);
 let callback,fetches=[];
 const win={};
 const attrs={'data-doc':'entry:e2','data-doc-key':'entry:e2','data-entry':'e2'};
 const frame={getAttribute:k=>attrs[k],closest:()=>({id:'p1'})};
 const context={window:{addEventListener:(_name,fn)=>callback=fn},docFrame:source=>source===win?frame:null,
  convoFrame:()=>false,convoFrameAllowed:()=>false,rid:'session',fetch:(url,init)=>{fetches.push({url,body:JSON.parse(init.body)});return Promise.resolve();}};
 vm.runInNewContext(code,context);
 callback({source:{},data:{wbDoc:'mermaid-error',docKey:'entry:e2',error:'ignored'}});
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'wrong',error:'ignored'}});
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'entry:e2',panel:'p999',entry:'e999',error:'syntax error\nstack'}});
 assert.deepEqual(fetches,[{url:'/s/session/board/mermaid-error',body:{panel:'p1',entry:'e2',error:'syntax error'}}]);
 context.convoFrame=()=>true;
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'entry:e2',error:'chat'}});
 assert.equal(fetches.length,1);
});
test('companion view hydration uses server HTML, mounts sandbox before insertion, verifies height and disposes stale frames',async()=>{
 const src=read('dashboard-companion-messenger.js');
 const code=src.slice(src.indexOf('    const replyFrames = new Set();'),src.indexOf('    function dispose() {'));
 const attrs={'data-doc-key':'companion:m1:0','data-sandbox':'allow-scripts','data-srcdoc':'trusted doc'};
 let installed,requests=[];
 const frame={style:{},attrs:{},isConnected:false,contentWindow:{postMessage(){}},
  setAttribute(k,v){assert.equal(this.isConnected,false);this.attrs[k]=v;},getAttribute(k){return this.attrs[k];},
  addEventListener(){}};
 const placeholder={getAttribute:k=>attrs[k],replaceWith(f){assert.equal(f.attrs.sandbox,'allow-scripts');assert.equal(f.attrs.srcdoc,'trusted doc');installed=f;f.isConnected=true;}};
 const bubble={isConnected:true,ownerDocument:{createElement:()=>frame},querySelectorAll:()=>[placeholder]};
 const context={global:{},S:{},docRef:()=>({documentElement:{getAttribute:()=> 'dark'}}),
  fetchImpl:()=>async url=>{requests.push(url);return {ok:true,json:async()=>({html:'server rendered'})};}};
 vm.runInNewContext(code+'\n globalThis.api={hydrateReply,replyMessage,replyFrames};',context);
 context.api.hydrateReply(bubble,{id:'u1',sender:'user',text:'<ws:view></ws:view>'});
 assert.equal(requests.length,0);
 context.api.hydrateReply(bubble,{id:'m1',sender:'companion',text:'prose\n\n<ws:view></ws:view>'});
 for(let i=0;i<10;i++)await Promise.resolve();
 assert.equal(requests[0],'/api/companion/phone/render?message=m1');
 assert.equal(bubble.innerHTML,'server rendered');assert.equal(installed,frame);
 const post=(source,key,height)=>context.api.replyMessage({source,data:{wbDoc:'height',docKey:key,height}});
 post({},attrs['data-doc-key'],888);assert.equal(frame.style.height,undefined);
 post(frame.contentWindow,'wrong',888);assert.equal(frame.style.height,undefined);
 post(frame.contentWindow,attrs['data-doc-key'],420);assert.equal(frame.style.height,'420px');
 frame.isConnected=false;post(frame.contentWindow,attrs['data-doc-key'],500);assert.equal(context.api.replyFrames.size,0);
});
