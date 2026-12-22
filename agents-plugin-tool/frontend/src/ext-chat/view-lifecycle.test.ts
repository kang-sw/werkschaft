import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from './api.ts';
import type { ChatAPI, Conversation, Message, SendPayload } from './api.ts';
import { ChatView, cleanPaneCap } from './chat-view.ts';
import type { RoomOptions, RoomPane } from './chat-view.ts';
import { MailView } from './mail-view.ts';
import { ContactsOrgView } from './contacts-org-view.ts';
import { SearchView } from './search-view.ts';
import { detailPanel } from './detail-panel.ts';
import { captureView } from './snapshot.ts';

// Small DOM that models what these views depend on: connection, focus loss and
// scroll loss on detach, and layout boxes. Timers only run when a test asks.
type Handler=(event:Event)=>void;
class Node {
  children:Node[]=[];parent:Node|null=null;dataset:Record<string,string>={};attributes=new Map<string,string>();style:Record<string,string>={};
  className='';text='';value='';hidden=false;disabled=false;top=0;scrollHeight=500;box={top:0,bottom:100,left:0,right:100};onclick:(()=>void)|null=null;
  listeners=new Map<string,Handler[]>();readonly tag:string;
  classList={add:(...names:string[]):void=>{this.className=[...new Set([...this.className.split(' ').filter(Boolean),...names])].join(' ');}};
  constructor(tag:string,text=''){this.tag=tag;this.text=text;}
  get isConnected():boolean{let n:Node=this;while(n.parent)n=n.parent;return n===body;}
  get parentElement():Node|null{return this.parent;}
  get firstElementChild():Node|null{return this.children[0] || null;}
  get childElementCount():number{return this.children.length;}
  get nextElementSibling():Node|null{return this.parent?.children[this.parent.children.indexOf(this)+1] || null;}
  get textContent():string{return this.text+this.children.map(n=>n.textContent).join('');}
  set textContent(text:string){this.replaceChildren();this.text=text;}
  get scrollTop():number{return this.isConnected?this.top:0;}
  set scrollTop(value:number){if(this.isConnected)this.top=value;}
  contains(node:Node|null):boolean{for(let n=node;n;n=n.parent)if(n===this)return true;return false;}
  all():Node[]{return [this,...this.children.flatMap(n=>n.all())];}
  detach():void{
    if(!this.parent)return;const focused=this.contains(dom.activeElement);
    this.parent.children.splice(this.parent.children.indexOf(this),1);this.parent=null;
    if(focused)dom.activeElement=body;for(const n of this.all())n.top=0;
  }
  insertBefore(n:Node,before:Node|null):void{n.detach();n.parent=this;const at=before?this.children.indexOf(before):-1;if(at<0)this.children.push(n);else this.children.splice(at,0,n);}
  append(...nodes:Node[]):void{for(const n of nodes)this.insertBefore(n,null);}
  prepend(...nodes:Node[]):void{for(const n of nodes.reverse())this.insertBefore(n,this.children[0] || null);}
  replaceChildren(...nodes:Node[]):void{for(const n of [...this.children])n.detach();this.text='';this.append(...nodes);}
  replaceWith(n:Node):void{const p=this.parent!,at=p.children[p.children.indexOf(this)+1] || null;this.detach();p.insertBefore(n,at);}
  remove():void{this.detach();}
  setAttribute(k:string,v:string):void{this.attributes.set(k,v);}
  querySelector():null{return null;}
  querySelectorAll(tag:string):Node[]{return this.all().filter(n=>n!==this && n.tag===tag);}
  closest(selector:string):Node|null{for(let n:Node|null=this;n;n=n.parent)if(selector==='[data-detail-mode]' && n.dataset.detailMode)return n;return null;}
  getBoundingClientRect():object{return this.box;}
  focus():void{if(this.isConnected)dom.activeElement=this;}
  dispatchEvent(event:Event):boolean{const own=(this as unknown as Record<string,Handler|undefined>)['on'+event.type];own?.(event);for(let n:Node|null=this;n;n=n.parent){for(const h of n.listeners.get(event.type) || [])h(event);if(!event.bubbles)break;}return true;}
}
const body=new Node('body');
const dom={body,activeElement:body as Node|null,hidden:false,createElement:(tag:string)=>new Node(tag),createElementNS:(_:string,tag:string)=>new Node(tag),createTextNode:(text:string)=>new Node('text',text),querySelector:()=>null};
const timers=new Map<number,()=>void>();let timerID=0;
const runTimers=():void=>{for(const [id,run] of [...timers]){timers.delete(id);run();}};
const win={wsT:(k:string)=>k,setTimeout:(run:()=>void)=>{timers.set(++timerID,run);return timerID;},clearTimeout:(id:number)=>{timers.delete(id);},WsHoldConfirm:{attach:(n:Node,o:{onConfirm():void})=>{n.onclick=()=>o.onConfirm();}}};
const getComputedStyle=(n:Node):object=>({overflow:n.style.overflow || 'visible'});
for(const [name,value] of Object.entries({document:dom,window:win,HTMLElement:Node,getComputedStyle}))Object.defineProperty(globalThis,name,{value,configurable:true});

const node=(value:unknown):Node=>value as Node;
const element=(value:Node):HTMLElement=>value as unknown as HTMLElement;
const tick=():Promise<void>=>new Promise(resolve=>setImmediate(resolve));
const named=(root:Node,name:string):Node[]=>root.all().filter(n=>n.className.split(' ').includes(name));
const labelled=(root:Node,text:string):Node=>{const hit=root.all().find(n=>n.tag==='button' && n.textContent===text);assert(hit,'missing button '+text);return hit;};
const message=(id:string,ts:number,extra:Partial<Message>={}):Message=>({ext_msg_id:id,client_msg_id:'',delivery_state:'committed',ts_ms:ts,sort_key:String(ts).padStart(20,'0'),sender_ext_id:'alice',text_md:id,plain_fallback:id,ext_tags_json:'',deleted_at_ms:0,conversation_ext_id:'a',...extra} as Message);
const room=(id:string,extra:Partial<Conversation>={}):Conversation=>({conversation_ext_id:id,kind:'group',display_name:id,topic:'',local_last_read_ts_ms:0,local_last_read_ext_msg_id:'',unread_count:0,...extra} as Conversation);
const folder=(id:string,role=''):Conversation=>room(id,{kind:'mail_folder',folder_role:role});

interface Call {path:string;signal?:AbortSignal}
function fixture(rows:Record<string,Message[]>={}){
  const calls:Call[]=[],held:{path:string;release(value?:unknown):void}[]=[];
  const state={hold:'',send:async(p:SendPayload):Promise<{message:Message}>=>({message:message('server',90,{client_msg_id:p.client_msg_id,conversation_ext_id:p.conversation_ext_id})}),conversations:[] as Conversation[]};
  const api={plugin:(id:string)=>'/'+id,room:(_:string,id:string)=>'/room/'+id,send:(_:string,p:SendPayload)=>state.send(p),
    call:async(path:string,_method='GET',_body?:unknown,signal?:AbortSignal):Promise<unknown>=>{
      calls.push({path,signal});
      const answer=():unknown=>path.includes('/messages')?{messages:rows[/room\/([^/]+)/.exec(path)![1]!] || [],has_more_older:false}:path.includes('/conversations')?{conversations:state.conversations}:path.includes('/search')?{hits:[message('hit',1)]}:path.includes('/users')?{users:[{ext_user_id:'u',display_name:'User'}]}:{};
      if(state.hold && path.includes(state.hold))return new Promise(resolve=>held.push({path,release:value=>resolve(value ?? answer())}));
      return answer();
    }} as unknown as ChatAPI;
  const count=(part:string):number=>calls.filter(c=>c.path.includes(part)).length;
  const options=(caps:string[]=['send','threads']):Omit<RoomOptions,'room'>=>({api,plugin:'p',workspace:'w',caps:new Set(caps),limits:{},ctx:{plugin:'p',mention:()=>{},channel:()=>{},quote:()=>{}}});
  const sheet=new Node('div');sheet.dataset.detailMode='overlay';body.replaceChildren(sheet);dom.activeElement=body;dom.hidden=false;timers.clear();
  return {api,calls,held,state,count,options,sheet};
}
async function chat(rows:Record<string,Message[]>,rooms:Conversation[],caps?:string[]){
  const f=fixture(rows),view=new ChatView(f.options(caps));f.sheet.append(node(view.host));view.update(rooms);await tick();return {...f,view};
}
const draft=(pane:RoomPane,text:string):void=>{pane.composer.text.value=text;};
const submit=(pane:RoomPane):void=>{node(pane.composer.sendButton).onclick!();};

test('a suspended chat performs no reads or projections and revalidates when resumed',async()=>{
  const rows={a:[message('one',10)]},f=await chat(rows,[room('a')]),pane=f.view.pane!;
  runTimers();await tick();assert.equal(f.count('mark-read'),1);
  rows.a.push(message('two',20));pane.settle();assert.equal(timers.size,1);
  f.view.setActive(false);assert.equal(timers.size,0,'suspension cancels the read timer');
  const before=f.calls.length;
  f.view.refresh();pane.settle();await pane.markVisible();f.view.update([room('a',{display_name:'Renamed'})]);await tick();
  assert.equal(f.calls.length,before);assert.equal(timers.size,0);assert(!node(f.view.sidebar).textContent.includes('Renamed'));
  f.view.setActive(true);f.view.setActive(true);await tick();
  assert(node(f.view.sidebar).textContent.includes('Renamed'));assert(node(pane.host).textContent.includes('two'));
  assert.equal(f.calls.slice(before).filter(c=>c.path.includes('/messages')).length,1);assert.equal(f.count('sync-now'),1);
  runTimers();await tick();assert.equal(f.count('mark-read'),2);
  dom.hidden=true;rows.a.push(message('three',30));await pane.load();await pane.markVisible();assert.equal(f.count('mark-read'),2);
});

test('responses that land after suspension are dropped while the same view keeps scroll, draft and focus target',async()=>{
  const rows={a:[message('one',10)]},f=await chat(rows,[room('a')]),pane=f.view.pane!,composer=pane.composer.text;
  draft(pane,'kept');node(pane.timeline).scrollTop=140;node(f.view.sidebar).scrollTop=30;
  f.state.hold='/messages';rows.a=[message('late',20)];void pane.load();
  f.view.setActive(false);node(f.view.host).remove();f.held[0]!.release();await tick();
  assert(!node(pane.host).textContent.includes('late'));assert.equal(node(pane.error).textContent,'');
  f.state.hold='';f.sheet.append(node(f.view.host));f.view.setActive(true);
  assert.equal(pane.timeline.scrollTop,140);assert.equal(f.view.sidebar.scrollTop,30);
  await tick();assert.equal(f.view.pane,pane);assert.equal(pane.composer.text,composer);assert.equal(composer.value,'kept');assert(node(pane.host).textContent.includes('late'));
});

test('room and thread drafts, attachments and quotes stay dirty while hidden and return in place',async()=>{
  const f=await chat({a:[message('root',10)],b:[]},[room('a'),room('b')]),pane=f.view.pane!;
  assert.equal(f.view.hasUnsavedDrafts(),false);
  pane.composer.files=[new File(['x'],'x.txt')];assert.equal(f.view.hasUnsavedDrafts(),true);pane.composer.files=[];
  pane.composer.quote(message('root',10));assert.equal(f.view.hasUnsavedDrafts(),true);pane.composer.reply='';
  pane.openThread('root');await tick();const thread=pane.threadPane!;draft(thread,'thread draft');
  f.view.pick('b');assert.equal(thread.suspended,true);assert.equal(f.view.hasUnsavedDrafts(),true);
  f.view.pick('a');assert.equal(pane.threadPane,thread);assert.equal(thread.suspended,false);
  node(pane.threadHost).all().find(n=>n.className==='ec-detail-close')!.onclick!();
  assert.equal(pane.threadPane,null);assert.equal(thread.disposed,false);assert.equal(f.view.hasUnsavedDrafts(),true);
  assert.equal(thread.rows.some(m=>m.delivery_state==='committed'),false,'closing sheds the loaded history');
  assert.equal(thread.list.nodes.size,0);assert.equal(node(thread.rowsHost).childElementCount,0);
  assert.deepEqual([...f.view.retainedPanes()].includes(thread),true);
  pane.openThread('other');await tick();pane.openThread('root');await tick();
  assert.equal(pane.threadPane,thread);assert.equal(thread.composer.text.value,'thread draft');
  assert.equal(thread.rows.some(m=>m.delivery_state==='committed'),true,'reopen refetches the shed history');
  draft(thread,'');pane.closeThread();assert.equal(thread.disposed,true);assert.equal(f.view.hasUnsavedDrafts(),false);
});

test('many closed draft threads shed histories and DOM but keep composer, attempts and scroll until reopen',async()=>{
  const roots=['r1','r2','r3','r4'],history=roots.map((id,i)=>message(id,(i+1)*10));
  const f=await chat({a:history},[room('a')]),pane=f.view.pane!,ok=f.state.send,closed:RoomPane[]=[];
  for(const [i,id] of roots.entries()){
    pane.openThread(id);await tick();const thread=pane.threadPane!;
    assert.equal(thread.rows.filter(m=>m.delivery_state==='committed').length,history.length);
    assert(thread.list.nodes.size>0);
    if(i%2===0){f.state.send=async()=>{throw new Error('down');};draft(thread,'boom '+id);submit(thread);await tick();assert.equal(thread.attempts.size,1);assert.equal(thread.retries.size,1,'the failed attempt renders a retry while open');}
    else f.state.send=ok;
    draft(thread,'draft '+id);
    node(thread.timeline).scrollTop=100+i;node(thread.timeline).dispatchEvent(new Event('scroll'));
    pane.closeThread();closed.push(thread);
    assert.equal(pane.threads.get(id),thread);assert.equal(thread.disposed,false);assert.equal(thread.suspended,true);
    assert.equal(thread.composer.text.value,'draft '+id);
    assert.equal(thread.rows.some(m=>m.delivery_state==='committed'),false,id+' committed history shed');
    assert.equal(thread.list.nodes.size,0,id+' keyed DOM shed');assert.equal(node(thread.rowsHost).childElementCount,0);
    assert.equal(thread.retries.size,0,id+' retry buttons shed');
    assert.deepEqual(thread.pendingScroll,[100+i]);
    if(i%2===0){assert.equal(thread.rows.length,1);assert.equal(thread.rows[0]!.delivery_state,'failed');}
    else assert.equal(thread.rows.length,0);
  }
  assert.equal(pane.threads.size,roots.length);
  assert.equal(closed.reduce((n,t)=>n+t.rows.length,0),2,'only outstanding attempt rows survive across closed threads');
  assert.equal(closed.reduce((n,t)=>n+t.list.nodes.size,0),0);
  assert.equal(f.view.hasUnsavedDrafts(),true);
  const snapThread=captureView(f.view).panes[0]!.threads.find(t=>t.rootId==='r1')!;
  assert.equal(snapThread.composer.text,'draft r1');assert.deepEqual(snapThread.scroll,[100]);
  assert.equal(snapThread.attempts[0]?.payload.text_md,'boom r1');assert.equal(snapThread.attempts[0]?.row?.delivery_state,'failed');
  const before=f.count('/messages');
  pane.openThread('r3');await tick();const reopened=pane.threadPane!;
  assert.equal(reopened,closed[2]);assert.equal(reopened.composer.text.value,'draft r3');assert.equal(reopened.attempts.size,1);
  assert.equal(f.count('/messages'),before+1,'reopen lazily refetches exactly once');
  assert.equal(reopened.rows.filter(m=>m.delivery_state==='committed').length,history.length);
  assert.equal(reopened.rows.some(m=>m.delivery_state==='failed'),true);assert.equal(reopened.retries.size,1);
  assert(reopened.list.nodes.size>0);assert.equal(node(reopened.timeline).scrollTop,102);
});

test('a send settling while its thread is closed does not revive the shed history',async()=>{
  const f=await chat({a:[message('root',10)]},[room('a')]),pane=f.view.pane!;
  pane.openThread('root');await tick();const thread=pane.threadPane!;
  let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;}),ok=f.state.send;
  f.state.send=async p=>{await gate;return ok(p);};
  draft(thread,'inflight');submit(thread);assert.equal(thread.attempts.size,1);
  pane.closeThread();
  assert.equal(pane.threads.get('root'),thread);
  assert.equal(thread.rows.length,1);assert.equal(thread.rows[0]!.delivery_state,'sending');
  assert.equal(thread.list.nodes.size,0);assert.equal(thread.retries.size,0);
  release();await tick();await tick();
  assert.equal(thread.disposed,true,'the settled clean thread is pruned, not revived');
  assert.equal(pane.threads.has('root'),false);assert.equal(f.view.hasUnsavedDrafts(),false);
});

test('a send failing while its thread is closed keeps only its attempt row until reopen',async()=>{
  const f=await chat({a:[message('root',10),message('second',20)]},[room('a')]),pane=f.view.pane!;
  pane.openThread('root');await tick();const thread=pane.threadPane!;
  let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;}),ok=f.state.send;
  f.state.send=async()=>{await gate;throw new Error('down');};
  draft(thread,'boom closed');submit(thread);pane.closeThread();
  assert.equal(thread.rows.length,1);assert.equal(thread.rows[0]!.delivery_state,'sending');assert.equal(thread.list.nodes.size,0);
  release();await tick();await tick();
  assert.equal(pane.threads.get('root'),thread);assert.equal(thread.attempts.size,1);
  assert.equal(thread.rows.length,1);assert.equal(thread.rows[0]!.delivery_state,'failed');
  assert.equal(thread.rows.some(m=>m.delivery_state==='committed'),false);
  assert.equal(thread.list.nodes.size,0);assert.equal(thread.retries.size,0,'retry DOM is not rebuilt while closed');
  f.state.send=ok;pane.openThread('root');await tick();
  assert.equal(pane.threadPane,thread);assert.equal(thread.attempts.size,1);
  assert.equal(thread.rows.filter(m=>m.delivery_state==='committed').length,2);
  assert.equal(thread.rows.some(m=>m.delivery_state==='failed'),true);assert.equal(thread.retries.size,1);
  named(node(thread.host),'ec-retry')[0]!.onclick!();await tick();await tick();
  assert.equal(thread.attempts.size,0);assert.equal(f.view.hasUnsavedDrafts(),false);
});

test('a load landing after its thread closed cannot repopulate the shed history',async()=>{
  const rows={a:[message('root',10),message('second',20)]},f=await chat(rows,[room('a')]),pane=f.view.pane!;
  pane.openThread('root');await tick();const thread=pane.threadPane!;
  assert.equal(thread.rows.filter(m=>m.delivery_state==='committed').length,2);
  draft(thread,'keep me');
  f.state.hold='/messages';const loading=thread.load();
  pane.closeThread();
  assert.equal(thread.rows.length,0);assert.equal(thread.list.nodes.size,0);
  f.held.find(h=>h.path.includes('/messages'))!.release({messages:[message('late',99)],has_more_older:false});
  await loading;await tick();
  assert.equal(thread.rows.some(m=>m.ext_msg_id==='late'),false,'stale response dropped');
  assert.equal(thread.rows.some(m=>m.delivery_state==='committed'),false);assert.equal(thread.list.nodes.size,0);
  f.state.hold='';rows.a.push(message('late',99));
  pane.openThread('root');await tick();
  assert.equal(pane.threadPane,thread);assert.equal(thread.composer.text.value,'keep me');
  assert.equal(thread.rows.some(m=>m.ext_msg_id==='late'),true,'reopen refetches');
  assert.equal(thread.rows.filter(m=>m.delivery_state==='committed').length,3);
});

test('failed sends stay dirty until delivered, echoed or dismissed',async()=>{
  const rows:Record<string,Message[]>={a:[message('one',10)]},f=await chat(rows,[room('a')]),pane=f.view.pane!,ok=f.state.send;
  const fail=async():Promise<string>=>{f.state.send=async()=>{throw new ApiError({message:'down',retry_after_ms:60000});};draft(pane,'text');submit(pane);await tick();assert.equal(pane.composer.text.value,'');assert.equal(f.view.hasUnsavedDrafts(),true);return [...pane.attempts.keys()][0]!;};
  await fail();const retry=named(node(pane.host),'ec-retry')[0]!;assert.equal(retry.disabled,true);
  f.view.setActive(false);assert.equal(timers.size,0,'suspension owns the retry timer');
  [...pane.attempts.values()][0]!.retryAt=0;f.view.setActive(true);assert.equal(retry.disabled,false);await tick();
  f.state.send=ok;retry.onclick!();await tick();assert.equal(f.view.hasUnsavedDrafts(),false);
  const id=await fail();rows.a!.push(message('echo',95,{client_msg_id:id}));await pane.load();
  assert.equal(f.view.hasUnsavedDrafts(),false,'an echo settles a lost response');
  await fail();labelled(node(pane.host),'js.extchat.dismiss').onclick!();
  assert.equal(f.view.hasUnsavedDrafts(),false);assert(!pane.rows.some(m=>m.delivery_state==='failed'));
});

test('a send that completes while suspended settles state and projects only on resume',async()=>{
  const f=await chat({a:[]},[room('a')]),pane=f.view.pane!;let release!:()=>void;
  const send=f.state.send,gate=new Promise<void>(resolve=>{release=resolve;});f.state.send=async p=>{await gate;return send(p);};
  draft(pane,'text');submit(pane);f.view.setActive(false);assert.equal(f.view.hasUnsavedDrafts(),true);
  release();await tick();assert.equal(f.view.hasUnsavedDrafts(),false);assert(!node(pane.host).textContent.includes('server'));
  f.view.setActive(true);assert(node(pane.host).textContent.includes('server'));
});

test('a room that leaves the server list stays reachable until its draft is settled',async()=>{
  const f=await chat({a:[],b:[]},[room('a'),room('b')]),pane=f.view.pane!;draft(pane,'unsent');
  f.view.update([room('b')]);assert.equal(pane.disposed,false);assert.equal(f.view.pane,pane);assert(node(f.view.sidebar).textContent.includes('a'));
  f.view.update([room('b')]);assert.equal(f.view.rooms.length,2);
  submit(pane);await tick();assert.equal(pane.disposed,true);assert.equal(f.view.selected,'b');assert.deepEqual(f.view.rooms.map(c=>c.conversation_ext_id),['b']);
});

test('clean room caches are bounded and drafts are never evicted',async()=>{
  const rooms=Array.from({length:cleanPaneCap+4},(_,i)=>room('r'+i)),f=await chat({},rooms);
  f.view.pick('r0');const dirty=f.view.pane!;draft(dirty,'unsent');
  for(const c of rooms.slice(1))f.view.pick(c.conversation_ext_id);await tick();
  assert.equal(f.view.panes.size,cleanPaneCap+2);assert.equal(f.view.panes.get('r0'),dirty);assert.equal(f.view.panes.has('r1'),false);
  f.view.dispose();assert.equal(f.view.panes.size,0);assert.equal(dirty.disposed,true);assert.equal(f.view.hasUnsavedDrafts(),false);
});

test('narrow chat shows one pane, keeps keyboard focus visible and reads only an open timeline',async()=>{
  const f=fixture({a:[message('one',10)]}),view=new ChatView(f.options()),host=node(view.host);
  f.sheet.append(host);view.setNarrow(true);view.update([room('a')]);await tick();runTimers();await tick();
  assert.equal(host.dataset.chatPane,'rooms');assert.equal(f.calls.length,0,'an unopened timeline loads and reads nothing');
  node(view.list.nodes.get('a')!.node).focus();node(view.list.nodes.get('a')!.node).onclick!();await tick();
  assert.equal(host.dataset.chatPane,'timeline');assert.equal(dom.activeElement,node(view.pane!.timeline));
  runTimers();await tick();assert.equal(f.count('mark-read'),1);assert.equal(f.count('sync-now'),1);
  const back=named(host,'ec-back')[0]!;assert.equal(back.textContent,'js.files.back');assert.equal(back.parent,node(view.pane!.header));
  back.focus();back.onclick!();
  assert.equal(host.dataset.chatPane,'rooms');assert.equal(view.pane!.suspended,true);assert.equal(dom.activeElement,node(view.list.nodes.get('a')!.node));
  view.setNarrow(false);assert.equal(host.dataset.chatPane,undefined);assert.equal(named(host,'ec-back').length,0);assert.equal(view.pane!.suspended,false);
  const input=node(view.pane!.composer.text);input.focus();view.setNarrow(true);
  assert.equal(host.dataset.chatPane,'timeline');assert.equal(dom.activeElement,input,'narrowing keeps the field in use');
});

async function mail(rows:Record<string,Message[]>,rooms:Conversation[]){
  const f=fixture(rows),view=new MailView(f.options(['send']));f.sheet.append(node(view.host));view.update(rooms);await tick();return {...f,view};
}

test('mail reads only a body that is on screen and uncovered',async()=>{
  const f=await mail({inbox:[message('one',10)]},[folder('inbox')]),pane=f.view.pane!,reader=node(pane.mailBody);
  const shown=reader.box;reader.box={...shown,top:200,bottom:300};await pane.markVisible();assert.equal(f.count('mark-read'),0,'scrolled out');
  reader.box={...shown,bottom:0};await pane.markVisible();assert.equal(f.count('mark-read'),0,'not laid out');
  reader.box=shown;const cover=detailPanel(element(f.sheet),'cover');await pane.markVisible();assert.equal(f.count('mark-read'),0,'covered');
  cover.close();f.view.setActive(false);await pane.markVisible();assert.equal(f.count('mark-read'),0,'suspended');
  f.view.setActive(true);await tick();await pane.markVisible();assert.equal(f.count('mark-read'),1);
});

test('mail scrolled out of a narrow card sideways stays unread until its body is reached',async()=>{
  const f=await mail({inbox:[message('one',10)]},[folder('inbox')]),pane=f.view.pane!,content=node(f.view.host);
  const at=(left:number):void=>{for(const n of [node(pane.reader),node(pane.mailBody)])n.box={top:0,bottom:100,left,right:left+80};};
  content.style.overflow='auto hidden';content.box={top:0,bottom:100,left:0,right:60};
  at(60);await pane.markVisible();assert.equal(f.count('mark-read'),0,'past the right edge of the scroller');
  at(-80);await pane.markVisible();assert.equal(f.count('mark-read'),0,'past the left edge');
  content.style.overflow='visible';content.box={top:0,bottom:100,left:0,right:0};at(100);
  await pane.markVisible();assert.equal(f.count('mark-read'),0,'outside the card itself');
  at(20);node(pane.mailBody).box={top:0,bottom:100,left:100,right:180};await pane.markVisible();assert.equal(f.count('mark-read'),0,'outside the reader');
  at(20);await pane.markVisible();assert.equal(f.count('mark-read'),1,'a box that does not clip hides nothing');
});

test('mail metadata is a draft and an acknowledged send clears it without moving focus',async()=>{
  const f=await mail({inbox:[],sent:[]},[folder('inbox'),folder('sent','sent')]),source=f.view.pane!,to=source.composer.metaInputs.get('to')!;
  source.composer.metaInputs.get('in_reply_to')!.value='hidden';assert.equal(f.view.hasUnsavedDrafts(),false);
  to.value='bob';assert.equal(f.view.hasUnsavedDrafts(),true);draft(source,'hello');
  let release!:()=>void;const send=f.state.send,gate=new Promise<void>(resolve=>{release=resolve;});f.state.send=async p=>{await gate;return send(p);};
  submit(source);const sent=f.view.pane!;assert.notEqual(sent,source);
  const next=node(sent.composer.text);next.focus();release();await tick();
  assert.equal(dom.activeElement,next,'completion keeps the composer in use attached');
  assert.equal(to.value,'');assert.equal(source.composer.text.value,'');assert.equal(f.view.hasUnsavedDrafts(),false);
});

test('a relocated mail failure moves its retry snapshot without leaving the folder being used',async()=>{
  const f=await mail({inbox:[],sent:[]},[folder('inbox'),folder('sent','sent')]);f.state.conversations=[folder('inbox'),folder('sent','sent'),folder('new')];
  let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;});
  f.state.send=async()=>{await gate;throw new ApiError({message:'down',conversation_ext_id:'new'});};
  draft(f.view.pane!,'hello');submit(f.view.pane!);f.view.pick('inbox');const using=f.view.pane;release();await tick();
  assert.equal(f.view.pane,using);assert.equal(f.view.panes.get('sent')!.attempts.size,0);assert.equal(f.view.panes.get('new')!.attempts.size,1);assert.equal(f.view.hasUnsavedDrafts(),true);
});

test('contacts and search abort hidden work and repeat it when resumed',async()=>{
  const f=fixture();f.state.hold='/users';
  const contacts=new ContactsOrgView(f.api,'p','w',new Set(['user_directory']),false,()=>{}),host=node(contacts.host);f.sheet.append(host);
  contacts.setActive(false);assert.equal(f.calls[0]!.signal!.aborted,true);f.held[0]!.release();await tick();assert(!host.textContent.includes('User'));
  f.state.hold='';contacts.setActive(true);await tick();assert(host.textContent.includes('User'));assert.equal(f.count('/users'),2);
  contacts.setActive(false);contacts.setActive(true);await tick();assert.equal(f.count('/users'),2,'settled results are not refetched');
  const typed=host.all().find(n=>n.tag==='input')!;typed.value='ali';typed.dispatchEvent(new Event('input'));assert.equal(timers.size,1);
  contacts.setActive(false);assert.equal(timers.size,0);contacts.setActive(true);await tick();assert(f.calls.at(-1)!.path.includes('q=ali'));contacts.dispose();

  const search=new SearchView(f.api,'p','w',new Set(),()=>{}),root=node(search.host);f.sheet.append(root);
  const input=root.all().find(n=>n.tag==='input')!;input.value='first';f.state.hold='/search';
  root.children[0]!.dispatchEvent(new Event('submit'));search.setActive(false);assert.equal(f.calls.at(-1)!.signal!.aborted,true);
  input.value='not submitted';f.held.at(-1)!.release();await tick();assert.equal(named(root,'ec-search-hit').length,0);
  f.state.hold='';search.setActive(true);await tick();assert.equal(named(root,'ec-search-hit').length,1);assert(f.calls.at(-1)!.path.includes('q=first'));
  search.dispose();const total=f.calls.length;search.setActive(false);search.setActive(true);assert.equal(f.calls.length,total);
});
