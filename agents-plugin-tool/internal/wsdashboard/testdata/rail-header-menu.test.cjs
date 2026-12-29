'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = require('./asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-rail-popovers.js');
function harness(sys = true, dragFirst = false) {
  const copied = [], posted = [], toasts = [], timers = [];
  let ctx;
  class El {
    constructor(cls = '', parent = null) { this.cls = cls; this.parentNode = parent; this.children = []; this.attrs = {}; this.events = {}; this.style = {}; this.isConnected = true; this.classList = {add:x=>{this.cls += " "+x;}, contains: x => cls.split(' ').includes(x)}; }
    appendChild(el) { el.parentNode = this; this.children.push(el); return el; }
    get firstChild() { return this.children[0]; }
    setAttribute(k,v) { this.attrs[k] = v; }
    querySelector(sel) { return this.children.find(el => '.' + el.cls === sel) || null; }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return this.attrs[k] ?? null; }
    addEventListener(k,f) { (this.events[k] ||= []).push(f); }
    closest(sel) { for(let el = this; el; el = el.parentNode) if(sel.split(',').some(s => { s = s.trim(); return s.startsWith('.') ? el.cls.split(' ').includes(s.slice(1).split('[')[0]) && (!s.includes('[') || el.getAttribute(s.split('[')[1].slice(0,-1)) !== null) : el.cls === s; })) return el; return null; }
    contains(el) { for(;el;el=el.parentNode) if(el===this)return true; return false; }
    getBoundingClientRect() { return {left:0,top:0,right:100,bottom:25}; }
    focus() { ctx.doc.activeElement = this; }
    remove() { this.parentNode.children = this.parentNode.children.filter(x => x !== this); this.isConnected = false; }
    fire(type, props = {}) { const e = {target:this,clientX:10,clientY:10,preventDefault(){this.defaultPrevented=true;},stopPropagation(){},...props}; for(const fn of this.events[type] || []) fn(e); return e; }
  }
  const railEl = new El('rail'), doc = new El(), win = new El();
  doc.body = new El();
  ctx = vm.createContext({ railEl, doc, window:win, WsRail:{itemKey:()=> "group"}, shell:false, rcRailPayload:()=>null, rdPeers:()=>[{},{}], root:{hasAttribute:k=>k==="data-sysopen" && sys}, rp:{P:null},
    rdrag:false, rdragged:false, RM_HOLD:500, RD_SLOP:5, rmHold:null, rmHeld:false,
    mk:(tag,cls,text) => Object.assign(new El(cls),{textContent:text}),
    rpBtn:(cls,text)=>Object.assign(new El(cls),{textContent:text}), gIcon:()=>new El('i'),
    wsT:(k,v)=> k+(v ? ':'+v : ''), copyText:p=>copied.push(p),
    browsePost:(route,body,done)=>posted.push({route,body,done}), toast:t=>toasts.push(t),
    railPopClose:()=>{if(ctx.rp.P)ctx.rp.P.close();ctx.rp={P:null};},
    railPopBtn:()=>ctx.rp.btn, railPopPlace:()=>{}, railPopRootState:()=>{}, railEditing:()=>false, region:()=>railEl,
    setTimeout:fn=>{timers.push(fn);return timers.length;}, clearTimeout:()=>{}
  });
  const interactions = require('./asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-rail-interactions.js');
  vm.runInContext(interactions.slice(interactions.indexOf('  function rdStart(e)'), interactions.indexOf('  function rdBegin()')),ctx);
  if (dragFirst) railEl.addEventListener('pointerdown',ctx.rdStart);
  vm.runInContext(source.slice(source.indexOf('  function railHeaderInfo'),source.indexOf('  // --- plain-folder git init')),ctx);
  if (!dragFirst) railEl.addEventListener('pointerdown',ctx.rdStart);
  function header(cls, raw, groupCls = cls === 'wsbar' ? 'rws' : 'rwt') {
    const group = railEl.appendChild(new El(groupCls)); group.setAttribute(cls === 'wsbar'?'data-ws':'data-g',raw);
    const bar=group.appendChild(new El(cls));
    if(cls==='wsbar') { bar.appendChild(new El('nm')); bar.appendChild(new El('rmore')); }
    return bar;
  }
  function fire(h,type='contextmenu',props={}) { return railEl.fire(type,{target:h,...props}); }
  function buttons() { return ctx.rp.P.el.children[0].children[1].children; }
  return {ctx,header,fire,buttons,copied,posted,toasts,timers,El};
}
test('repo and accepted/pending/rejected worktrees preserve native drive and UNC paths',()=>{
  for(const cls of ['wsbar','wthd']) for(const raw of ['D:\Workspace\Repo name','\\server\share\repo']) {
    const h=harness(), el=h.header(cls,raw);
    assert.equal(h.fire(el).defaultPrevented,true);
    assert.equal(h.ctx.rp.ws,raw);
    const bs=h.buttons(); assert.equal(bs.length,2);
    assert.equal(bs[0].children[1].textContent,'js.rail.menu.openfolder');
    bs[0].fire('click');
    assert.equal(h.posted[0].route,'fs/act');
    assert.deepEqual(JSON.parse(JSON.stringify(h.posted[0].body)),{path:'',action:'open',root:raw});
    h.posted[0].done(true,{}); assert.equal(h.toasts.pop(),'js.toast.openednative');
    h.posted[0].done(false,'pruned'); assert.equal(h.toasts.pop(),'js.toast.openfail:pruned');
    h.fire(el); h.buttons()[1].fire('click'); assert.equal(h.copied[0],raw);
  }
});
test('remote viewers only copy; empty paths and unregistered groups are excluded',()=>{
  const h=harness(false), el=h.header('wsbar','/repo');
  h.fire(el); assert.equal(h.buttons().length,1); h.buttons()[0].fire('click');
  assert.deepEqual(h.copied,['/repo']); assert.equal(h.posted.length,0);
  for(const raw of ['', '   ']) assert.equal(h.fire(h.header('wthd',raw)).defaultPrevented,undefined);
  assert.equal(h.fire(h.header('wsbar','/repo','rws rws-unreg')).defaultPrevented,undefined);
});
test('child buttons support right click like session rows, while left click remains untouched',()=>{
  const h=harness(), el=h.header('wthd','D:\repo');
  for(const cls of ['rnew','rdel','rpwt','r-config-gear']) {
    const b=el.appendChild(new h.El(cls));
    assert.equal(h.fire(b).defaultPrevented,true);
    assert.equal(h.fire(b,'click').defaultPrevented,undefined);
  }
  assert.equal(h.fire(el,'click').defaultPrevented,undefined);
});
test('keyboard navigation, repeated context menu and touch use the same popover',()=>{
  const h=harness(), el=h.header('wsbar','/repo');
  h.fire(el,'keydown',{key:'F10',shiftKey:true});
  const p=h.ctx.rp.P, bs=h.buttons(); assert.equal(h.ctx.doc.activeElement,bs[0]);
  bs[0].parentNode.fire('keydown',{target:bs[0],key:'ArrowDown'});
  assert.equal(h.ctx.doc.activeElement,bs[1]);
  bs[0].parentNode.fire('keydown',{target:bs[1],key:'Home'});
  assert.equal(h.ctx.doc.activeElement,bs[0]);
  h.fire(el); assert.equal(h.ctx.rp.P,p);
  h.fire(el,'pointerdown',{pointerType:'touch',isPrimary:true,pointerId:1});
  h.timers.pop()(); assert.equal(h.ctx.rmHeld,true); assert.equal(h.ctx.rp.P,p);
});
test('without the model picker Escape and outside clicks dismiss a real header menu',()=>{
  const h=harness(), {ctx}=h, el=h.header('wsbar','/repo');
  assert.equal(ctx.window.WsModelPicker,undefined);
  ctx.doc.querySelector=()=>null;
  ctx.permFullOpen=()=>false;
  ctx.RAIL_WIDE=null;
  const close=ctx.railPopClose, calls=[];
  ctx.railPopClose=restore=>{ if(ctx.rp.P) calls.push(restore); close(); };
  vm.runInContext(source.slice(source.indexOf('  if ((railEl || framed) && WsRail) {')),ctx);
  h.fire(el);
  assert.equal(ctx.window.fire('keydown',{key:'Escape',target:h.buttons()[0]}).defaultPrevented,true);
  assert.equal(ctx.rp.P,null);
  for(const event of ['click','contextmenu']) {
    h.fire(el);
    ctx.doc.fire(event,{target:h.buttons()[0]});
    assert.ok(ctx.rp.P);
    ctx.doc.fire(event,{target:ctx.doc.body});
    assert.equal(ctx.rp.P,null);
  }
  assert.deepEqual(calls,[true,false,false]);
});
test('picker Escape stays with a header picker but reaches session layers before their picker',()=>{
  const h=harness(), {ctx}=h;
  ctx.doc.querySelector=()=>null;
  ctx.permFullOpen=()=>false;
  ctx.RAIL_WIDE=null;
  vm.runInContext(source.slice(source.indexOf('  if ((railEl || framed) && WsRail) {')),ctx);
  h.fire(h.header('wsbar','/repo'));
  const target=new h.El('picker');
  ctx.window.WsModelPicker={owns:(owner,node)=>owner===ctx.rp.P.el && node===target};
  const escape=()=>ctx.window.fire('keydown',{key:'Escape',target});
  assert.ok(!escape().defaultPrevented);
  assert.ok(ctx.rp.P);
  for(const kind of ['lead','row','sess']) {
    let calls=0;
    ctx.rp={kind,P:{el:new h.El(),back(){calls++;return true;}}};
    assert.equal(escape().defaultPrevented,true);
    assert.equal(calls,1);
  }
});
test('host helper and shared dismissal/placement retain transport and interaction contracts',()=>{
  const assets=path.join(__dirname,'../assets');
  assert.match(['dashboard.js','dashboard-layout-answers.js'].map(f=>fs.readFileSync(path.join(assets,f),'utf8')).join(''),/function browsePost\(route, body, done\) \{ post\("\/s\/host0\/" \+ route, body, done\); \}/);
  const post=fs.readFileSync(path.join(assets,'dashboard-composer-input.js'),'utf8');
  assert.match(post,/credentials: "same-origin"/); assert.match(post,/"Content-Type": "application\/json"/);
  assert.match(source,/rp.P.el.contains\(t\)/);
  assert.match(source,/header \? \(rp.more \? b.closest\("\.wsbar"\) : b\).getBoundingClientRect\(\)/);
  const tables=path.join(__dirname,'../../wsi18n/tables');
  for(const file of fs.readdirSync(tables).filter(f=>f.endsWith('.json'))) {
    assert.ok(JSON.parse(fs.readFileSync(path.join(tables,file),'utf8'))['js.rail.menu.openfolder'],file);
  }
});

test('real repo toggle and peer worktree touch holds belong to menu in either listener order',()=>{
  for (const dragFirst of [false,true]) for (const cls of ['wsbar','wthd']) {
    const h=harness(true,dragFirst), el=h.header(cls,'D:\repo');
    const target = cls === 'wsbar' ? el.appendChild(new h.El('wstog')) : el;
    h.fire(target,'pointerdown',{pointerType:'touch',isPrimary:true,pointerId:1,button:0});
    assert.equal(h.ctx.rdrag,false,'drag handler must not claim header touch');
    assert.equal(h.timers.length,1,'only menu timer starts');
    h.timers.pop()();
    assert.equal(h.ctx.rp.ws,'D:\repo');
    assert.equal(h.ctx.rmHeld,true);
    const click = h.ctx.window.fire('click',{target,detail:1});
    assert.equal(click.defaultPrevented,true,'held touch cannot toggle or navigate');
    h.fire(target,'pointerdown',{pointerType:'mouse',isPrimary:true,pointerId:2,button:0});
    assert.ok(h.ctx.rdrag,'mouse header reorder remains available with peers');
    assert.equal(h.ctx.rdrag.touch,false);
  }
});
