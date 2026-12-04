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
