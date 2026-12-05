const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),vm=require('node:vm');
function harness(conv=true){
 const requests=[],c={id:'store/a',loaded:true,selecting:false,sel:{harness:'alpha',model:'one',effort:'high'},conv:conv?{id:'old',backend:'alpha',model:'one',effort:'high'}:null};
 const x={wsT:(k,...a)=>[k,...a].join(':'),harnessPopoverPlace(){},harnessPopoverDraw(){},
   tkErrText:(s,v)=>v.error||String(s),tkFetch:(url,body,done)=>requests.push({url,body,done})};
 vm.createContext(x);
 vm.runInContext(fs.readFileSync(__dirname+'/assets/dashboard-tracker-support.js','utf8'),x);
 Object.assign(x,{supChats:{[c.id]:c},supDraw(){},supSetConv:(c,v)=>{c.conv=v;},
  supChoices:{harnesses:[
   {harness:'alpha',available:true,models:[{id:'one'},{id:'no-think',thinking:false}],efforts:['low','high']},
   {harness:'beta',available:true,models:[{id:'two',efforts:['high']}],efforts:['low','high']},
   {harness:'offline',available:false,error:'missing',models:[],efforts:[]},
   {harness:'durable',available:true,harness_switch:false,models:[],efforts:[]}
  ]}});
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
