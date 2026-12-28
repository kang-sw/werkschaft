const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
function func(source, name) {
  const m = source.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert.ok(m, name); return m[0];
}
test('hide completes an in-flight docframe replacement, keeps both frames mounted and only pauses them', () => {
  const root = { children: [], removeChild(n) { this.children.splice(this.children.indexOf(n),1); n.parentNode = null; }, replaceChild(n, old) { const i=this.children.indexOf(old); this.children[i]=n; n.parentNode=this; old.parentNode=null; } };
  class Element {
    constructor(tag, text) {
      this.tagName=tag.toUpperCase(); this.style={}; this.attrs={class:'doc-frame', 'data-srcdoc':text || ''}; this.listeners={}; this.parentNode=null;
      this.classList={contains:c=>(this.attrs.class||'').split(' ').includes(c), add:c=>{if(!this.classList.contains(c))this.attrs.class+=' '+c;}, remove:c=>{this.attrs.class=(this.attrs.class||'').split(' ').filter(x=>x!==c).join(' ');}};
    }
    get isConnected() { return this.parentNode===root; }
    get attributes() { return Object.entries({...this.attrs,...(this.style.height ? {style:'height:'+this.style.height} : {})}).map(([name,value])=>({name,value})); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    setAttribute(k,v) { this.attrs[k]=v; if(k==='style')this.style.height=v.split(':')[1]; }
    removeAttribute(k) { delete this.attrs[k]; }
    addEventListener(k,fn) { this.listeners[k]=fn; }
  }
  const old=new Element('iframe','OLD'), next=new Element('iframe','NEW');
  old.style.height=next.style.height='400px'; root.children=[old,next]; old.parentNode=next.parentNode=root;
  const timers=[], posts=[], cancelled=[], context={ convoFrame:()=>false, convoFrameSwap(){}, mockupObserver:null, shHidden:false, frameSizes:new Map([[old,400]]), frameSizeFrame:7, mountTimer:1, mountGen:0, mountList:[old,next], mountTask:true, frameRevealMs:2000,
    window:{wbHistory:{keep(){return {apply(){}};}}}, doc:{createElement:tag=>new Element(tag)},
    q:(sel)=>root.children.filter(n=>n.tagName==='IFRAME' && (!sel.includes('data-mockup-src') || n.hasAttribute('data-mockup-src'))), postDoc(f,m){posts.push([f.getAttribute('data-srcdoc'),m.wbDoc,m.paused]);},
    setTimeout(fn){timers.push(fn);return timers.length;}, clearTimeout(){}, cancelAnimationFrame(id){cancelled.push(id);}, requestAnimationFrame(fn){return 1;}
  };
  vm.createContext(context);
  const board=readAssetSource('wsdashboard','dashboard-board-staging.js'), frames=readAssetSource('wsdashboard','dashboard-frames.js');
  vm.runInContext(['frameNext','frameReveal'].map(n=>func(board,n)).join('')+['boardBands','frameNear','syncMockupFrames','mountFrame','unmountFrame','pauseDocFrames'].map(n=>func(frames,n)).join(''),context);
  assert.ok(!/function suspendDocFrames/.test(frames), 'no all-frame unmount on session hide');
  context.frameNext(next,old); context.shHidden=true; context.pauseDocFrames(true);
  assert.equal(root.children.length,1,'the finished replacement leaves one live frame'); const live=root.children[0];
  assert.equal(live,next,'the new frame stays mounted, not a placeholder'); assert.equal(live.tagName,'IFRAME');
  assert.equal(live.classList.contains('doc-frame-next'),false); assert.equal(live.getAttribute('aria-hidden'),null); assert.equal(live.style.height,'400px');
  assert.deepEqual(cancelled,[7]); assert.equal(context.mountList.length,0); assert.equal(context.mountTask,false); assert.equal(context.frameSizes.size,0);
  assert.deepEqual(posts.slice(-1),[['NEW','pause',true]],'the surviving frame is told to pause');
  context.shHidden=false; context.pauseDocFrames(false);
  assert.deepEqual(posts.slice(-2),[['NEW','pause',false],['NEW','size',undefined]],'and to resume and report its height on show'); assert.equal(root.children[0],next,'a show remounts nothing');
  timers.forEach(fn=>fn()); assert.equal(root.children.length,1,'stale fallback cannot revive OLD or hide NEW');
});

test('terminal cache safety rejects in-flight list and create callbacks', () => {
  const source=readAssetSource('wsdashboard','terminal.js'), callbacks=[];
  const gate=source.match(/cacheSafe: (function \(\) \{[^\n]+\})/)[1];
  const context={ sessionActive:true, sessionEpoch:0, listWait:null, creating:0, missingSeq:0, worktree:'', ROWS:24, guessCols:()=>80, hooks:{post(route,body,done){callbacks.push(done);}}, show(){}, REFUSAL:{}, wsT:k=>k };
  vm.createContext(context); vm.runInContext('var safe='+gate+';'+func(source,'create'),context);
  assert.equal(context.safe(),true); context.listWait=[]; assert.equal(context.safe(),false); context.listWait=null;
  context.missingSeq=1; assert.equal(context.safe(),false,'terminals still being reopened keep the frame uncached'); context.missingSeq=0;
  context.create({},()=>{}); assert.equal(context.safe(),false,'a pending create may introduce a runtime after hide');
  callbacks.shift()(false,'unavailable'); assert.equal(context.safe(),true);
});
