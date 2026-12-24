const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const read=name=>fs.readFileSync(path.join(__dirname,'../assets',name),'utf8');
const {readAssetSource}=require('./asset-source.cjs');
function bridge(){
 const chat=read('dashboard-conversation-frames.js');
 const src=readAssetSource('wsdashboard','dashboard-frames.js');
 const start=src.indexOf('  window.addEventListener("message", function (e) {');
 const code=src.slice(start,src.indexOf('\n  });',start)+6);
 let callback,fetches=[];
 const win={};
 const attrs={'data-doc':'entry:e2','data-doc-key':'entry:e2','data-entry':'e2'};
 const panel={id:'p1'};
 const frame={isConnected:true,getAttribute:k=>attrs[k],closest:selector=>selector==='.entry-panel'?panel:null};
 const context={window:{addEventListener:(_name,fn)=>callback=fn},$:()=>null,docFrame:source=>source===win?frame:null,
  onSessionBoot(){},entriesBox:()=>null,rid:'session',fetch:(url,init)=>{
   fetches.push({url,method:init.method,body:JSON.parse(init.body)});
   return Promise.resolve();
  }};
 vm.runInNewContext(chat+'\n'+code,context);
 return {callback,win,attrs,panel,context,fetches,moveToChat(){context.entriesBox=()=>({contains:f=>f===frame});}};
}
test('Mermaid browser feedback requires a verified board source and derives its immutable identity',()=>{
 const {callback,win,fetches,moveToChat}=bridge();
 callback({source:{},data:{wbDoc:'mermaid-error',docKey:'entry:e2',error:'ignored'}});
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'wrong',error:'ignored'}});
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'entry:e2',panel:'p999',entry:'e999',error:'syntax error\nstack'}});
 assert.deepEqual(fetches,[{url:'/s/session/board/mermaid-error',method:'POST',body:{panel:'p1',entry:'e2',error:'syntax error'}}]);
 moveToChat();
 callback({source:win,data:{wbDoc:'mermaid-error',docKey:'entry:e2',error:'chat'}});
 assert.equal(fetches.length,1);
});

test('render feedback uses only dashboard and frame identity and keeps chart and view failures distinct',()=>{
 const {callback,win,context,fetches}=bridge();
 context.rid='session/a';
 const send=data=>callback({source:win,data:{
  wbDoc:'render-error',docKey:'entry:e2',rid:'forged',panel:'p999',entry:'e999',
  source:'private spec',stack:'private trace',...data
 }});
 send({kind:'chart',view:2,chart:1,error:'bad data\nstack'});
 send({kind:'chart',view:2,chart:2,error:'bad data\rstack'});
 send({kind:'view',view:2,error:'mount failed\u2028stack'});
 send({kind:'chart',view:1000000,chart:1000000,error:'limit'});
 const post=body=>({url:'/s/session%2Fa/board/render-error',method:'POST',body:{panel:'p1',entry:'e2',...body}});
 assert.deepEqual(fetches,[
  post({kind:'chart',view:2,chart:1,error:'bad data'}),
  post({kind:'chart',view:2,chart:2,error:'bad data'}),
  post({kind:'view',view:2,error:'mount failed'}),
  post({kind:'chart',view:1000000,chart:1000000,error:'limit'})
 ]);
});

test('render feedback rejects unverified, stale, chat and malformed messages',()=>{
 const {callback,win,attrs,panel,context,fetches,moveToChat}=bridge();
 const chart={wbDoc:'render-error',docKey:'entry:e2',kind:'chart',view:1,chart:1,error:'bad data'};
 const send=overrides=>callback({source:win,data:{...chart,...overrides}});
 callback({source:{},data:chart});
 send({docKey:'wrong'});
 attrs['data-doc']='entry:e3';
 send();
 attrs['data-doc']='entry:e2';
 attrs['data-entry']='e0';
 send();
 attrs['data-entry']='e2';
 panel.id='p0';
 send();
 panel.id='p1';
 context.rid='';
 send();
 context.rid='session';
 for(const value of [undefined,0,1.5,'1',1000001]){
  send({view:value});
  send({chart:value});
 }
 send({kind:'mermaid'});
 send({kind:'view'});
 send({kind:'view',chart:null});
 send({error:42});
 send({error:' \nstack'});
 moveToChat();
 send();
 assert.deepEqual(fetches,[]);
});
