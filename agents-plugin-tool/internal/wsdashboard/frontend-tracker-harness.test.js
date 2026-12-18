const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),vm=require('node:vm');
function harness(conv=true,opts={}){
 const requests=[],c={id:'store/a',loaded:true,selecting:false,sel:{harness:'alpha',model:'one',effort:'high'},conv:conv?{id:'old',backend:'alpha',model:'one',effort:'high'}:null};
 const disabled=new Set((opts.disabled||[]).map(k=>String(k).toLowerCase()));
 let policyGen=0;
 const norm=names=>{const out=[];for(const item of (Array.isArray(names)?names:String(names==null?'':names).split(','))){const k=String(item==null?'':item).trim().toLowerCase();if(k&&!out.includes(k))out.push(k);}return out;};
 const x={wsT:(k,...a)=>[k,...a].join(':'),harnessPopoverPlace(){},harnessPopoverDraw(){},
   tkErrText:(s,v)=>v.error||String(s),tkFetch:(url,body,done)=>requests.push({url,body,done}),
   wsDisabledHarness:(name)=>{let k=String(name==null?'':name).trim().toLowerCase();if(k==='pi')k='werk';return !!k&&disabled.has(k);},
   wsDisabledHarnessNames:()=>Array.from(disabled),
   wsHarnessPolicyGen:()=>policyGen,
   wsAdoptChoicesDisabled:(v,expectedGen)=>{if(expectedGen!==undefined&&expectedGen!==policyGen)return false;if(!v||!Array.isArray(v.disabled_harnesses))return false;const next=norm(v.disabled_harnesses);const changed=next.join(',')!==Array.from(disabled).join(',');disabled.clear();next.forEach(k=>disabled.add(k));if(changed)policyGen++;return true;},
   wsSetDisabledHarnesses:(names)=>{const next=norm(names);const changed=next.join(',')!==Array.from(disabled).join(',');disabled.clear();next.forEach(k=>disabled.add(k));if(changed)policyGen++;return Array.from(disabled);}};
 vm.createContext(x);
 vm.runInContext(fs.readFileSync(__dirname+'/assets/dashboard-tracker-support.js','utf8'),x);
 const defaultChoices=[
   {harness:'alpha',available:true,models:[{id:'one'},{id:'no-think',thinking:false}],efforts:['low','high']},
   {harness:'beta',available:true,models:[{id:'two',efforts:['high']}],efforts:['low','high']},
   {harness:'offline',available:false,error:'missing',models:[],efforts:[]},
   {harness:'durable',available:true,harness_switch:false,models:[],efforts:[]}
 ];
 Object.assign(x,{supChats:{[c.id]:c},supDraw(){},supSetConv:(c,v)=>{c.conv=v;},
  supChoices:{harnesses:opts.choices||defaultChoices,disabled_harnesses:opts.disabled_harnesses||[]}});
 const adapter=x.trackerHarnessAdapter(c);
 return {x,c,adapter,requests};
}
test('Tracker same-harness picks select only their field and block duplicate requests',()=>{
 const {c,adapter:a,requests:r}=harness();
 a.apply({model:'no-think'});a.apply({effort:'low'});
 assert.equal(r.length,1);assert.equal(r[0].url,'/support/stores/store%2Fa/select');
 assert.deepEqual(JSON.parse(JSON.stringify(r[0].body)),{model:'no-think'});
 assert.equal(a.gates().inFlight,true);
 r[0].done(200,{selection:{harness:'alpha'},conversation:{id:'old',backend:'alpha',model:'no-think'}});
 a.apply({effort:'low'});
 assert.deepEqual(JSON.parse(JSON.stringify(r[1].body)),{effort:'low'});
 assert.equal(c.selecting,true);
});
test('Tracker open conversation stages with replacement warning and confirms optional model and effort',()=>{
 const {adapter:a,requests:r,c}=harness();
 assert.equal(a.pickTarget('beta'),'stage');assert.equal(r.length,0);
 assert.match(a.strings.warning('beta'),/js.sup.switch.warn:beta/);
 let completed;
 a.commit('beta','two','high',(msg,live)=>{completed={msg,live};});
 assert.deepEqual(JSON.parse(JSON.stringify(r[0].body)),{harness:'beta',model:'two',effort:'high'});
 r[0].done(200,{selection:{harness:'beta',model:'two',effort:'high'},conversation:{id:'new',backend:'beta'}});
 assert.equal(c.conv.id,'new');assert.deepEqual(completed,{msg:'',live:true});
});
test('Tracker with no conversation commits only harness immediately',()=>{
 const {adapter:a,requests:r}=harness(false);
 assert.equal(a.pickTarget('beta'),'commit');
 a.commit('beta','two','high',()=>{});
 assert.deepEqual(JSON.parse(JSON.stringify(r[0].body)),{harness:'beta'});
});
test('Tracker choices keep every harness, disable unavailable entries, and honor effort support',()=>{
 const {adapter:a,requests:r}=harness();
 assert.deepEqual(Array.from(a.targets(),x=>x.harness),['alpha','beta','offline','durable']);
 assert.equal(a.targets()[2].available,false);assert.match(a.targets()[2].tooltip,/js.sup.unavail/);
 a.commit('offline','','',()=>{});assert.equal(r.length,0);
 assert.deepEqual(Array.from(a.efforts('alpha','no-think')),[]);
 assert.deepEqual(Array.from(a.efforts('beta','two')),['high']);
 assert.deepEqual(Array.from(a.efforts('durable','')),[]);
});
test('Tracker select failure releases the request gate and reports inline completion',()=>{
 const {adapter:a,requests:r}=harness();let completed;
 a.commit('beta','','',(msg,live)=>{completed={msg,live};});
 r[0].done(409,{error:'busy'});
 assert.equal(a.gates().inFlight,false);assert.deepEqual(completed,{msg:'busy',live:true});
});
test('Tracker choices restrict to support-profile harnesses and hide disabled targets while preserving direct Pi',()=>{
 const choices=[
  {harness:'claude',profile:'tracker-support-claude',available:true,models:[{id:'opus'}],efforts:['high']},
  {harness:'codex',profile:'',available:true,models:[{id:'gpt-5'}],efforts:['high']},
  {harness:'legacy',available:true,models:[{id:'old'}],efforts:['low']},
  {harness:'blocked',profile:'tracker-support-blocked',support:false,available:true,models:[],efforts:[]},
  {harness:'pi-rpc',profile:'tracker-support-pi',available:true,models:[{id:'pi-m'}],efforts:['high']},
  {harness:'werk',profile:'tracker-support-werk',available:true,models:[{id:'gpt-5'}],efforts:['high']}
 ];
 const {x,adapter:a,requests:r}=harness(false,{choices});
 assert.deepEqual(Array.from(a.targets(),t=>t.harness),['claude','legacy','pi-rpc','werk'],'empty and explicit non-support profiles are excluded; omitted legacy profile stays selectable');
 assert.equal(x.supChoiceDisabled('pi'),false);
 x.wsSetDisabledHarnesses(['werk']);
 assert.deepEqual(Array.from(a.targets(),t=>t.harness),['claude','legacy','pi-rpc'],'disabled werk hides while direct Pi stays');
 a.commit('werk','','',()=>{});
 assert.equal(r.length,0,'disabled target is refused before select');
 assert.equal(a.pickTarget('pi-rpc'),'commit');
 a.commit('pi-rpc','','',()=>{});
 assert.equal(r.length,1);
 assert.deepEqual(JSON.parse(JSON.stringify(r[0].body)),{harness:'pi-rpc'});
 x.wsSetDisabledHarnesses(['werk','pi-rpc']);
 assert.deepEqual(Array.from(a.targets(),t=>t.harness),['claude','legacy']);
 assert.equal(a.pickTarget('pi-rpc'),'commit');
 a.commit('pi-rpc','','',()=>{});
 assert.equal(r.length,1,'disabled direct Pi target is refused');
});
test('Tracker stale /support/choices reply cannot re-enable a disabled harness',()=>{
 const choices=[
  {harness:'claude',profile:'tracker-support-claude',available:true,models:[{id:'opus'}],efforts:['high']},
  {harness:'werk',profile:'tracker-support-werk',available:true,models:[{id:'gpt-5'}],efforts:['high']}
 ];
 const {x,c,adapter:a,requests:r}=harness(false,{choices});
 c.pop=true;
 a.load(()=>{});
 assert.equal(r.length,1);
 const staleOpen=r[0];
 x.wsSetDisabledHarnesses(['werk']);
 x.supAccountChanged();
 assert.equal(r.length,2,'account change starts a fresh choices read');
 staleOpen.done(200,{harnesses:choices,disabled_harnesses:[]});
 assert.deepEqual(Array.from(x.wsDisabledHarnessNames()),['werk'],'stale reply cannot re-enable werk');
 assert.equal(x.supChoicesBusy,true,'stale reply cannot release the replacement request gate');
 r[1].done(200,{harnesses:choices,disabled_harnesses:['werk']});
 assert.equal(x.supChoicesBusy,false);
 assert.deepEqual(Array.from(a.targets(),t=>t.harness),['claude']);
 a.load(()=>{});
 assert.equal(r.length,3);
 x.wsSetDisabledHarnesses([]);
 r[2].done(200,{harnesses:choices,disabled_harnesses:['werk']});
 assert.deepEqual(Array.from(x.wsDisabledHarnessNames()),[],'stale policy-generation reply cannot re-disable werk');
 assert.deepEqual(Array.from(a.targets(),t=>t.harness),['claude','werk']);
});
