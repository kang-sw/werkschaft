const {test}=require('node:test');
const assert=require('node:assert/strict');
const vm=require('node:vm');
const {readAssetSource}=require('./asset-source.cjs');
const source=readAssetSource('wsdashboard','dashboard.js');
function fn(n) {
 const a=source.indexOf('\n  function '+n+'(');
 assert.ok(a>=0,n);
 const b=source.indexOf('\n  }\n',a);
 return source.slice(a,b+5);
}
function setup(){
 const calls=[], notices=[];
 class El{
  constructor(){this.children=[];this.listeners={};this.value='';}
  appendChild(e){this.children.push(e);return e;}
  setAttribute(k,v){this[k]=v;}
  addEventListener(k,f){this.listeners[k]=f;}
  focus(){this.focused=true;}
  showModal(){this.open=true;}
  close(){this.open=false;this.listeners.close();}
  remove(){this.removed=true;}
  getBoundingClientRect(){return {left:10,right:100,top:10,bottom:100};}
  fire(k,e={}){this.listeners[k]?.(e);}
 }
 const c={rid:'r1',hostedPage:true,root:{hasAttribute:()=>true},lead:{st:{id:'r1',process:true,can_control:true}},
 ctext:new El(),doc:{createElement:()=>new El(),body:new El()},
 wsT:k=>k,window:{},inlineRows:()=>[],region:()=>null,q:()=>[],cmdSel:null,binFiles:[],bangMode:()=>false,
 railPost:(url,body,done)=>calls.push({url,body,done}),noteWarn:x=>notices.push(x),leadErr:(s,t)=>t||String(s),
 leadFetch(){},grow(){},clearMentions(){},saveDraft(){},clearCommand(){c.cmdSel=null;},
 restoring:false,draftStore:null,cexecSend:()=>{throw Error('harness dispatch');},sendText:()=>c.ctext.value};
 c.leadCan=()=>c.lead.st.can_control;
 Object.assign(c, {
    commitOpenMention() {}, boardPopup: null,
    composerComputerUseIntercept() { return false; },
    composerCanComputerUse() { return false; },
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { c.voiceInput = !c.voiceInputDismissed && !!c.composerVoiceInput; }
  });
  vm.createContext(c);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-bundles.js'), c);
 vm.runInContext('var composerSleepBusy=false, composerSleepDialog=null;'+
 ['hasWindowCapture','composerWindowSendError','hostCommandList','composerCanSleep','commandList','commandRows','slashToken','composerSleepConfirm','composerSleepPost','composerSleepInvoke','sendMessageNow'].map(fn).join(''),c);
 return {c,calls,notices};
}
test('local picker works without host commands and obeys session gates',()=>{
 const {c}=setup(); assert.equal(c.commandList()[0].name,'sleep');assert.ok(c.slashToken('/sl',3));
 for(const change of [()=>c.hostedPage=false,()=>c.lead.st.process=false,()=>c.lead.st.can_control=false,()=>c.root.hasAttribute=()=>false,()=>c.lead.st.id='other']){
  // /insights only navigates, so it stays listed past the sleep gates.
  const x=setup();change.call(null);assert.deepEqual(Array.from(c.commandList(),y=>y.name),['insights']);
  c.hostedPage=x.c.hostedPage;c.lead=x.c.lead;c.root=x.c.root;
 }
 assert.equal(c.hostCommandList().length,0);
 assert.match(source,/commands: rid \? function \(q, done\) \{ done\(commandRows\(hostCommandList\(\), q\)\); \}/);
});
for(const mode of ['typed','selected','inline']) test(mode+' sleep intercepts before harness; safe response has no modal',()=>{
 const {c,calls}=setup();c.ctext.value=mode==='typed'?'  /sleep  ':'';
 if(mode==='selected')c.cmdSel={name:'sleep',args:null};
 if(mode==='inline'){c.ctext.value='sleep ';c.window.WsCapsules={command:()=>({name:'sleep',end:5})};}
 c.sendMessageNow();assert.equal(c.ctext.value,'');assert.equal(calls.length,1);
 assert.equal(calls[0].url,'/agents/r1/stop');assert.equal(calls[0].body.safe_only,true);
 calls[0].done(200,{},'');assert.equal(c.composerSleepDialog,null);
});
for(const action of ['cancel','escape','backdrop','confirm']) test('unsafe sleep dialog: '+action,()=>{
 const {c,calls}=setup();c.ctext.value='/sleep';c.sendMessageNow();calls[0].done(409,{},'busy');
 const d=c.composerSleepDialog;assert.ok(d.open);assert.equal(d.children[0].textContent,'js.sleep.title');assert.equal(d.children[1].textContent,'js.sleep.body');
 const [cancel,confirm]=d.children[2].children;assert.ok(cancel.focused);
 if(action==='cancel')cancel.fire('click');
 if(action==='escape')d.close(); // Native dialog Escape dispatches close.
 if(action==='backdrop')d.fire('click',{target:d,clientX:0,clientY:0});
 if(action==='confirm')confirm.fire('click');
 assert.ok(d.removed);assert.equal(c.composerSleepDialog,null);assert.ok(c.ctext.focused);
 assert.equal(calls.length,action==='confirm'?2:1);
 if(action==='confirm')assert.deepEqual(Object.keys(calls[1].body),[]);
});
test('stop errors surface a notice',()=>{
 const {c,calls,notices}=setup();c.composerSleepInvoke();calls[0].done(0,{},'offline');assert.deepEqual(notices,['offline']);
});
