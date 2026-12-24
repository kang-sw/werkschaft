const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const {readAssetSource}=require('./asset-source.cjs');
const asset=n=>fs.readFileSync(path.join(__dirname,'../assets',n),'utf8');
test('initial boot records mountBoard inside bootSession and restores booting state after failure',()=>{
  const source=asset('dashboard-lifecycle.js').split('  if (framed) shFrameInit();')[0];
  function run(fail){
    const calls=[],c={cardBoard:true,window:{WsCards:{bound:()=>false},wsDashboardBooting:false},live:false,gmenu:false,worktree:false,
      hostedPage:false,handedPage:false,mode:'session',doc:{},swapBoot:false,location:{hash:''},bootingPanes:false,
      ConvoScroll:{pinPhased(){}},grid:{getAttribute:()=>null},q:()=>[],boardBoxes:()=>[],region:()=>null};
    c.swapStep=(op,fn)=>{calls.push('begin:'+op);try{return fn();}finally{calls.push('end:'+op);}};
    for(const name of ['restoreOpen','mountFramesPaced','boardRestoreReload','applySent','startDraftRecovery','tlCount','apScan',
      'sessionAfterPaint','mountBoardOverview','bandBoard','syncBadge','fmtTimes','mermaid','math','pinConvo','restoreSessionView','nearTop','bindCapsuleNotes'])
      c[name]=()=>calls.push(name);
    c.mountBoardFiles=()=>{calls.push('files');if(fail)throw Error('mount failed');};
    c.mountBoardCards=()=>calls.push('cards');
    vm.createContext(c);
    if(fail)assert.throws(()=>vm.runInContext(source,c),/mount failed/);else vm.runInContext(source,c);
    assert.equal(c.window.wsDashboardBooting,false);
    assert.deepEqual(calls.slice(0,3),['begin:bootSession','begin:mountBoard','files']);
    if(!fail){
      assert.equal(calls[3],'cards');assert.equal(calls[4],'end:mountBoard');
      assert.equal(calls.at(-1),'end:bootSession');
      assert.equal(c.sessionBooted,true);
    }else assert.deepEqual(calls.slice(-2),['end:mountBoard','end:bootSession']);
  }
  run(false);run(true);
});
test('every non-modal input handler passes its real editor and closes attribution on exceptions',()=>{
  const popup=readAssetSource('wswhiteboard','board-popup-composer.js');
  const cases=[
    ['capsules.js',0,'editor','event'],['md-editor.js',0,'editorEl','isComposing'],
    ['ws-input.js',0,'field','trackMentions'],['dashboard-composer-keyboard.js',0,'ctext','grow'],
    ['dashboard-composer-exec.js',0,'ctext','cexecTrack'],['dashboard-composer-exec.js',1,'ctext','bangSync'],
    ['popup',0,'self','_syncVoiceProvenance']
  ];
  for(const [file,index,target,trigger]of cases){
    const source=file==='popup'?popup:file==='dashboard-composer-exec.js'?readAssetSource('wsdashboard',file):asset(file);
    const matches=[...source.matchAll(/var (?:inputJank|jank) = window\.WsJank[^\n]*;[\s\S]*?finally \{ if \((?:inputTok|tok)\) (?:inputJank|jank)\.end\((?:inputTok|tok)\); \}/g)];
    assert.ok(matches[index],file);
    const editor={tagName:'DIV',id:'structural'},events=[],boom=()=>{throw Error('handler failed');};
    const c={window:{WsJank:{begin(k,m,only){events.push(['begin',k,m,only]);return 'token';},end(t){events.push(['end',t]);}}},
      e:{stopPropagation:boom},editor,editorEl:editor,ctext:{wsc:{editor}},field:{wsc:{editor}},
      self:{_flowEl:editor,_syncVoiceProvenance:boom},trackMentions:boom,grow:boom,bangSync:boom,detached:false,isComposing:boom,
      cexecTrack:{get intact(){return boom();}}};
    vm.createContext(c);vm.runInContext('function handle(e){'+matches[index][0]+'}',c);
    assert.throws(()=>c.handle(c.e),/handler failed/,file);
    assert.equal(events[0][1],'input',file);assert.equal(events[0][2].op,'div:oninput',file);
    assert.equal(events[0][2].target,editor,file);assert.equal(events[0][3],true,file);
    assert.deepEqual(events[1],['end','token'],file);
  }
});
