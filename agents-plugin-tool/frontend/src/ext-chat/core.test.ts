import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { ApiError, ChatAPI, blobURL, holdButton, releaseUserDirectory, userDirectory, userDirectoryCap, userDirectoryWorkspaceCap } from './api.ts';
import type { HoldOptions } from '../lib/hold-confirm.ts';
import type { Conversation, Message, Plugin, Proposal, SendPayload } from './api.ts';
import { available, drawerAccent, byteCompare, composeTarget, preflight, roomVisible, tabs } from './capabilities.ts';
import { detailMode, detailOccludes, filterRooms, groupedMessage, eventWork, Generation, KeyedList, localDayKey, mergeMessages, ReadCursor } from './state.ts';
import { parseAST, renderBody, safeURL, unescapeText } from './wsext-render.ts';
import { Composer, ChatView, RoomPane } from './chat-view.ts';
import { SearchView } from './search-view.ts';
import { MailView } from './mail-view.ts';
import { ProposalTray } from './proposal-tray.ts';
import { ContactsOrgView, hierarchy, profile } from './contacts-org-view.ts';
import { detailPanel, ScrollMemory } from './detail-panel.ts';
import { TargetController } from './controller.ts';
import type { ControllerHub } from './controller.ts';
import type { Drawer } from './api.ts';

// A deliberately small DOM with mutation counters. No HTML parser is present:
// any accidental innerHTML use fails instead of making the test safe by accident.
class Node {
  tag: string; children: Node[]=[]; parent: Node|null=null; attributes=new Map<string,string>();
  dataset:Record<string,string>={};
  value=''; className=''; onclick:(()=>void)|null=null; href='';src='';loading='';rel='';target='';download='';alt='';text='';
  style:Record<string,string>={};isConnected=true;
  listeners=new Map<string,Array<(event:Event)=>void>>();
  classList={add:(...names:string[])=>{this.className=[...new Set([...this.className.split(' ').filter(Boolean),...names])].join(' ');},remove:(...names:string[])=>{this.className=this.className.split(' ').filter(n=>!names.includes(n)).join(' ');}};
  replaceChildren(...nodes:Node[]){for(const n of [...this.children])n.detach();this.text='';this.append(...nodes);}
  querySelector(_selector:string):null{return null;}
  querySelectorAll(selector:string):Node[]{return this.children.flatMap(n=>[...(n.tag===selector?[n]:[]),...n.querySelectorAll(selector)]);}
  contains(node:Node):boolean{for(let n:Node|null=node;n;n=n.parent)if(n===this)return true;return false;}
  closest(selector:string):Node|null{
    const matches=(n:Node):boolean=>{
      const s=selector.trim();
      if(s.startsWith('[')){
        const inner=s.slice(1,s.indexOf(']')),eq=inner.indexOf('='),name=(eq<0?inner:inner.slice(0,eq)).trim(),value=eq<0?undefined:inner.slice(eq+1).trim().replace(/^['"]|['"]$/g,'');
        if(name.startsWith('data-')){const key=name.slice(5).replace(/-([a-z])/g,(_m:string,c:string)=>c.toUpperCase()),actual=n.dataset[key];return value===undefined?actual!==undefined:actual===value;}
        const actual=n.attributes.get(name);return value===undefined?actual!==undefined:actual===value;
      }
      if(s.startsWith('.'))return n.className.split(' ').filter(Boolean).includes(s.slice(1));
      if(s.startsWith('#'))return n.getAttribute('id')===s.slice(1)||(n as unknown as {id?:string}).id===s.slice(1);
      return n.tag.toLowerCase()===s.toLowerCase();
    };
    for(let n:Node|null=this;n;n=n.parent)if(matches(n))return n;
    return null;
  }
  getBoundingClientRect():{top:number;bottom:number;left:number;right:number;width:number;height:number;x:number;y:number}{return {top:0,bottom:100,left:0,right:100,width:100,height:100,x:0,y:0};}
  focus(){}
  static operations=0;
  constructor(tag='text',text=''){this.tag=tag;this.text=text;}
  set innerHTML(_:string){throw Error('unsafe HTML');}
  set textContent(text:string){this.children=[];this.text=text;}
  get textContent():string{return this.text+this.children.map(n=>n.textContent).join('');}
  setAttribute(k:string,v:string){this.attributes.set(k,v);}
  append(...nodes:Node[]){for(const n of nodes)this.insertBefore(n,null);}
  prepend(...nodes:Node[]){let at=0;for(const n of nodes){n.detach();n.parent=this;this.children.splice(at++,0,n);}}
  insertBefore(n:Node,before:Node|null){Node.operations++;n.detach();n.parent=this;const i=before?this.children.indexOf(before):-1;if(i<0)this.children.push(n);else this.children.splice(i,0,n);}
  detach(){if(this.parent){this.parent.children.splice(this.parent.children.indexOf(this),1);this.parent=null;}}
  remove(){Node.operations++;this.detach();}
  replaceWith(n:Node){Node.operations++;const p=this.parent;if(!p)throw Error('missing parent');const i=p.children.indexOf(this);n.detach();p.children[i]=n;n.parent=p;this.parent=null;}
  get childElementCount():number{return this.children.length;}
  get parentElement():Node|null{return this.parent;}
  removeAttribute(k:string){this.attributes.delete(k);}
  getAttribute(k:string):string|null{return this.attributes.get(k) ?? null;}
  addEventListener(type:string,handler:(event:Event)=>void):void{const list=this.listeners.get(type)||[];list.push(handler);this.listeners.set(type,list);}
  removeEventListener(type:string,handler:(event:Event)=>void):void{const list=this.listeners.get(type)||[];this.listeners.set(type,list.filter(h=>h!==handler));}
  dispatchEvent(event:Event):boolean{
    const e=event as Event & {target?:unknown};
    if(e.target===undefined)try{e.target=this;}catch{/* native Event target is read-only */}
    for(let node:Node|null=this;node;node=node.parent){
      for(const handler of [...(node.listeners.get(e.type)||[])])handler(e);
      if(!e.bubbles)break;
    }
    return true;
  }
  get firstElementChild():Node|null{return this.children[0] || null;}
  get nextElementSibling():Node|null{if(!this.parent)return null;return this.parent.children[this.parent.children.indexOf(this)+1] || null;}
}
const dom={
  body:new Node('body'),
  activeElement:null as Node|null,
  hidden:false,
  getElementById:(_id:string)=>null,
  createElement:(tag:string)=>new Node(tag),
  createTextNode:(text:string)=>new Node('text',text),
  createElementNS:(_ns:string,tag:string)=>new Node(tag),
  querySelector:(selector:string):Node|null=>{
    const parts=selector.trim().split(/\s+/);
    const matchesPart=(n:Node,part:string):boolean=>{
      if(part.startsWith('#'))return n.getAttribute('id')===(part.slice(1).split(/[.[]/)[0])||(n as unknown as {id?:string}).id===part.slice(1);
      if(part.startsWith('.'))return n.className.split(' ').filter(Boolean).includes(part.slice(1).split(/[.[]/)[0]!);
      const tag=part.split(/[.[]/)[0]!;return !tag||n.tag.toLowerCase()===tag.toLowerCase();
    };
    let found:Node|null=null;
    const walk=(n:Node,depth:number):void=>{
      if(found)return;
      if(matchesPart(n,parts[depth]!)){
        if(depth===parts.length-1){found=n;return;}
      }
      const next=matchesPart(n,parts[depth]!)&&depth<parts.length-1?depth+1:depth;
      for(const c of n.children){walk(c,next);if(found)return;}
    };
    walk(dom.body,0);
    return found;
  },
  addEventListener:(_type:string,_handler:unknown)=>{},
  removeEventListener:(_type:string,_handler:unknown)=>{},
};
Object.defineProperty(globalThis,'document',{value:dom,configurable:true});
Object.defineProperty(globalThis,'window',{value:{wsT:(k:string)=>k,setTimeout,clearTimeout},configurable:true});
const asElement=(n:Node)=>n as unknown as HTMLElement;
const message=(id:string,client='',state='committed',ts=10):Message=>({ext_msg_id:id,client_msg_id:client,delivery_state:state,ts_ms:ts,sort_key:String(ts).padStart(20,'0'),text_md:'hello',plain_fallback:'hello',deleted_at_ms:0} as Message);
const drawerRow=(extra:Partial<Drawer>={}):Drawer=>({drawer_id:'d1',plugin_id:'p',domain:'chat',workspace_ext_id:'w',label:'',accent:'blue',hidden:false,plugin_status:'running',auth_state:'connected',unread_count:0,unread_mention_count:0,workspace_removed:false,...extra});
// A real controller behind an inert hub: no discovery, events or placement.
const controller=():TargetController=>new TargetController({
  api:{} as ChatAPI,pageVisible:true,plugins:()=>[],missing:()=>false,canDock:()=>false,reload:async()=>{},close:()=>{},
  dock:async()=>false,float:async()=>false,remove:async()=>{},resized:()=>{},releaseDirectory:()=>{},
} satisfies ControllerHub,drawerRow());
const folder=(id:string,role='sent',extra:Partial<Conversation>={}):Conversation=>({conversation_ext_id:id,kind:'mail_folder',folder_role:role,is_archived:false,tombstone:false,...extra} as Conversation);

test('capabilities select tabs independently of drawer domain and group stopped unknown plugins',()=>{
  const caps=new Set(['chat','mail','user_directory','dm']);
  assert.deepEqual(tabs(caps),['chat','contacts','mail','search']);
  assert.deepEqual(tabs(new Set()),['search']);
  assert.deepEqual(tabs(new Set(['org_tree'])),['contacts','search']);
  const p=(id:string,known:boolean,domains:string[]):Plugin=>({plugin_id:id,capabilities_known:known,domains} as Plugin);
  const plugins=[p('both',true,['chat','mail']),p('stopped',false,[]),p('mail',true,['mail'])];
  assert.deepEqual(available(plugins,'chat').known.map(p=>p.plugin_id),['both']);
  assert.deepEqual(available(plugins,'chat').unknown,available(plugins,'mail').unknown);
  assert.equal(roomVisible({kind:'channel_public'} as Conversation,caps,false),false);
  assert.equal(roomVisible({kind:'dm'} as Conversation,caps,false),true);
});

test('mail optimistic target uses live sent folder in bytewise order or selected fallback',()=>{
  const rows=[folder('z'),folder('a'),folder('0','sent',{is_archived:true}),folder('1','sent',{tombstone:true}),folder('inbox','inbox')];
  assert.equal(composeTarget(rows,'inbox'),'a');
  assert.equal(composeTarget([folder('inbox','inbox')],'inbox'),'inbox');
  // UTF-16 order differs from UTF-8 for supplementary and private-use code points.
  assert.ok(byteCompare('\uE000','\u{10000}')<0);
});

test('preflight counts UTF-8 bytes, individual files, aggregate bytes and attachment count',()=>{
  assert.equal(preflight('🙂',[],{max_text_bytes:3}),'text_limit');
  assert.equal(preflight('🙂',[],{max_text_bytes:4}),null);
  assert.equal(preflight(' ',[],{}),'empty');
  assert.equal(preflight('',[{size:1}],{}),null);
  assert.equal(preflight('x',[{size:6}],{max_attachment_bytes:5}),'file_limit');
  assert.equal(preflight('x',[{size:25*1024*1024+1}],{}),'file_limit');
  assert.equal(preflight('x',[{size:70*1024*1024},{size:70*1024*1024}],{}),'file_limit');
  assert.equal(preflight('x',Array.from({length:3},()=>({size:1})),{max_attachments_per_msg:2}),'count_limit');
});

test('echo reconciliation preserves one authoritative row and local read cursor never regresses',()=>{
  const optimistic=message('pending:c','c','sending');
  const committed=message('server','c','committed',12);
  assert.deepEqual(mergeMessages([optimistic],[committed]),[committed]);
  assert.deepEqual(mergeMessages([committed],[{...optimistic,delivery_state:'failed'}]),[committed]);
  const cursor=new ReadCursor(10,'b');
  assert.equal(cursor.advance(message('a','', 'committed',10)),false);
  assert.equal(cursor.advance(message('c','', 'committed',10)),true);
  assert.equal(cursor.advance(message('z','', 'sending',99)),false);
  assert.equal(cursor.advance(message('a','', 'committed',9)),false);
  assert.equal(cursor.id,'c');
  assert.deepEqual(mergeMessages([committed],[{...committed,tombstone:true}]),[]);
});

test('keyed updates preserve unaffected nodes and have zero idle DOM operations',()=>{
  const host=new Node('div'),list=new KeyedList<{id:string,text:string}>(asElement(host));
  const rows=Array.from({length:200},(_,i)=>({id:String(i),text:'message '+i}));
  const render=(r:{text:string})=>asElement(new Node('article',r.text));
  list.update(rows,r=>r.id,render);const stable=list.nodes.get('150')!.node;
  Node.operations=0;list.update(structuredClone(rows),r=>r.id,render);assert.equal(Node.operations,0);
  rows[100]!.text='edited';list.update(rows,r=>r.id,render);
  assert.equal(Node.operations,1);assert.equal(list.nodes.get('150')!.node,stable);
  Node.operations=0;list.update([...rows,{id:'last',text:'new'}],r=>r.id,render);
  assert.equal(Node.operations,1);assert.equal(list.nodes.get('150')!.node,stable);
  assert.equal(host.children.length,201);
});

test('safe AST renders all six tags as DOM data, daemon blobs and safe links',()=>{
  const visits:string[]=[],ctx={plugin:'test',mention:(id:string)=>visits.push('mention:'+id),channel:(id:string)=>visits.push('channel:'+id),quote:(id:string)=>visits.push('quote:'+id)};
  const raw=JSON.stringify({version:1,nodes:[
    {kind:'text',text:'&lt;img src=x onerror=alert(1)&gt; **safe** [bad](javascript:alert)'},
    {kind:'image',ref:'../../secret&amp;literal',alt:'&lt;unsafe&gt;'},
    {kind:'file',ref:'C:\\secret',name:'&lt;file&gt;',size:2},
    {kind:'mention',user:'u',label:'&lt;u&gt;'},
    {kind:'channel',id:'room',label:'Room'},
    {kind:'quote',msg:'m',author:'Author'},
    {kind:'card',title:'&lt;title&gt;',url:'javascript:alert(1)',body:'<script>no</script>'},
    {kind:'card',title:'safe',url:'https://example.com/?a=1&b=2'},
  ]});
  const body=renderBody('',raw,ctx) as unknown as Node;
  const all=(n:Node):Node[]=>[n,...n.children.flatMap(all)];
  const nodes=all(body);
  assert.ok(body.textContent.includes('<img src=x onerror=alert(1)>'));
  assert.equal(nodes.filter(n=>n.tag==='img').length,1);
  const image=nodes.find(n=>n.tag==='img')!;assert.equal(image.loading,'lazy');assert.ok(image.src.startsWith('/api/ext/chat/plugins/test/blobs/resolve?'));
  assert.ok(image.src.includes('ext_ref=..%2F..%2Fsecret%26amp%3Bliteral'));
  for(const n of nodes.filter(n=>n.tag==='button'))n.onclick?.();
  assert.deepEqual(visits,['mention:u','channel:room','quote:m']);
  assert.equal(nodes.some(n=>n.tag==='script'),false);
  assert.equal(nodes.filter(n=>n.tag==='a' && n.href.startsWith('javascript:')).length,0);
  const link=nodes.find(n=>n.href.startsWith('https:'))!;assert.equal(link.href,'https://example.com/?a=1&b=2');assert.equal(link.rel,'noopener noreferrer');
  assert.equal(safeURL('java\nscript:alert(1)'),null);assert.equal(safeURL('file:///etc/passwd'),null);
  assert.equal(parseAST('{"version":2,"nodes":[]}'),null);
  assert.equal(parseAST('x'.repeat(65537)),null);
  assert.ok(blobURL('p','https://untrusted').startsWith('/api/ext/chat/'));
});

test('JSON and multipart send carry one payload and repeated browser File values without paths',async()=>{
  const requests:{url:string;init:RequestInit}[]=[];
  const request:typeof fetch=async(input,init)=>{requests.push({url:String(input),init:init!});return new Response(JSON.stringify({message:message('server','client')}),{status:200,headers:{'Content-Type':'application/json'}});};
  const api=new ChatAPI(request),payload:SendPayload={workspace_id:'w',conversation_ext_id:'room/1',client_msg_id:'client',text_md:'text'};
  await api.send('p',payload,[]);
  assert.equal(requests[0]!.url,'/api/ext/chat/plugins/p/conversations/room%2F1/messages');
  assert.deepEqual(JSON.parse(String(requests[0]!.init.body)),payload);
  const files=[new File(['one'],'one.txt'),new File(['two'],'two.txt')];
  await api.send('p',payload,files);
  const form=requests[1]!.init.body as FormData;
  assert.equal(form.getAll('payload').length,1);assert.deepEqual(JSON.parse(String(form.get('payload'))),payload);
  assert.deepEqual(form.getAll('files').map(f=>(f as File).name),['one.txt','two.txt']);
  assert.equal(requests[1]!.init.credentials,'same-origin');
});

test('failed send retries retain exact ID, payload and files and obey retry delay',async()=>{
  const calls:{payload:SendPayload;files:readonly File[]}[]=[];const payload:SendPayload={workspace_id:'w',conversation_ext_id:'selected',client_msg_id:'same-id',text_md:'original'};
  const files=[new File(['a'],'a.txt')],attempt={payload,files,retryAt:0,error:''};
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{options:{plugin:'p',workspace:'w',api:{send:async(_p:string,p:SendPayload,f:readonly File[])=>{calls.push({payload:structuredClone(p),files:f});if(calls.length===1)throw new ApiError({message:'retry later',conversation_ext_id:'sent',retry_after_ms:60000});return {message:{...message('server','same-id'),conversation_ext_id:'sent'}};}}},rows:[],attempts:new Map([['same-id',attempt]]),render:()=>{},settle:()=>{}});
  await pane.sendAttempt(attempt);assert.equal(pane.rows[0]!.delivery_state,'failed');assert.equal(payload.conversation_ext_id,'sent');
  await pane.sendAttempt(attempt);assert.equal(calls.length,1);
  attempt.retryAt=0;await pane.sendAttempt(attempt);assert.equal(calls.length,2);
  assert.equal(calls[1]!.payload.client_msg_id,'same-id');assert.equal(calls[1]!.payload.text_md,'original');assert.equal(calls[1]!.files,files);
  assert.equal(pane.rows.length,1);assert.equal(pane.rows[0]!.ext_msg_id,'server');assert.equal(pane.attempts.size,0);
});

test('folder and organization hierarchy tolerates cycles and missing parents',()=>{
  const rows=[{id:'a',parent:'b'},{id:'b',parent:'a'},{id:'c',parent:'missing'}];
  assert.deepEqual(hierarchy(rows,r=>r.id,r=>r.parent).map(r=>r.row.id),['c','a','b']);
});

test('all eleven locales have actual extension client translations and matching placeholders',async()=>{
  const locales=['de','en','es','fr','it','ja','ko','pt-BR','ru','zh-Hans','zh-Hant'];
  const tables=await Promise.all(locales.map(async locale=>JSON.parse(await readFile(new URL('../../../internal/wsi18n/tables/'+locale+'.json',import.meta.url),'utf8')) as Record<string,string>));
  const english=tables[1]!,keys=Object.keys(english).filter(k=>k.startsWith('js.extchat.'));
  assert.ok(keys.length>=80);
  for(const [i,table] of tables.entries()){
    assert.deepEqual(Object.keys(table).filter(k=>k.startsWith('js.extchat.')).sort(),[...keys].sort(),locales[i]);
    for(const key of keys){assert.ok(table[key]?.trim(),locales[i]+': '+key);assert.deepEqual(table[key]!.match(/\{\d+\}/g) || [],english[key]!.match(/\{\d+\}/g) || [],locales[i]+': '+key);}
    if(locales[i]!=='en')assert.notEqual(table['js.extchat.unknown_until_started'],english['js.extchat.unknown_until_started']);
  }
});

test('SSE invalidations accept projector IDs, service targets and refetch markers without touching unrelated rooms',()=>{
  const active={plugin:'p',workspace:'w',room:'c'};
  assert.deepEqual(eventWork('message.upsert',{plugin_id:'p',payload:{workspace_ext_id:'w',conversation_ext_id:'c'}},active),{list:true,runtime:false,rooms:true,messages:true,proposals:false});
  const other=eventWork('message.upsert',{plugin_id:'p',payload:{workspace_ext_id:'w',conversation_ext_id:'other'}},active);
  assert.equal(other.messages,false);assert.equal(other.rooms,true);
  assert.equal(eventWork('proposal.created',{plugin_id:'p',payload:{workspace_ext_id:'w',conversation_ext_id:'c'}},active).proposals,true);
  assert.equal(eventWork('conversation.updated',{plugin_id:'p',payload:{workspace_id:'w',conversation_ext_id:'c'}},active).rooms,true);
  assert.equal(eventWork('message.upsert',{plugin_id:'different',payload:{refetch:true}},active).runtime,false);
  assert.deepEqual(eventWork('message.upsert',{plugin_id:'p',payload:{refetch:true}},active),{list:true,runtime:true,rooms:true,messages:true,proposals:true});
});

test('room metadata changes preserve the composer and rebuild preferences only on a preference change',()=>{
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  const room={...folder('r'),display_name:'Room',topic:'Topic',agent_read_opt_in:false,allow_approval_mode:false,pinned_local:false};
  let rebuilds=0;
  const composer={draft:'keep this draft'};
  Object.assign(pane,{options:{room},composer,threads:new Map(),title:{textContent:'Room'},topic:{textContent:'Topic'},prefControls:()=>rebuilds++});
  pane.updateRoom({...room,unread_count:2});
  assert.equal(rebuilds,0);assert.equal(pane.composer,composer);
  pane.updateRoom({...room,display_name:'Renamed',agent_read_opt_in:true});
  assert.equal(rebuilds,1);assert.equal(pane.title.textContent,'Renamed');assert.equal(pane.composer,composer);
});

test('mail follows a newly returned server folder on failure and success while moving the same retry snapshot',async()=>{
  const p:SendPayload={workspace_id:'w',conversation_ext_id:'new-sent',client_msg_id:'stable',text_md:'draft'};
  const files=[new File(['attachment'],'a.txt')],attempt={payload:p,files,retryAt:500,error:'retry'};
  const failed={...message('pending:stable','stable','failed'),conversation_ext_id:'new-sent'};
  const source=Object.create(RoomPane.prototype) as RoomPane,target=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(source,{options:{room:folder('old')},rows:[failed],attempts:new Map([['stable',attempt]]),render:()=>{}});
  Object.assign(target,{options:{room:folder('new-sent')},rows:[],attempts:new Map(),render:()=>{}});
  const view=Object.create(MailView.prototype) as MailView;let fetched=0,picked='';
  Object.assign(view,{rooms:[folder('old')],options:{plugin:'p',workspace:'w',api:{plugin:()=>'/plugins/p',call:async(path:string)=>{fetched++;assert.equal(path,'/plugins/p/conversations?workspace_id=w');return {conversations:[folder('old'),folder('new-sent')]};}}},update:(rooms:Conversation[])=>{view.rooms=rooms;},getPane:()=>target,pick:(id:string)=>{picked=id;}});
  await view.relocate(source,failed,attempt);
  assert.equal(fetched,1);assert.equal(picked,'new-sent');assert.equal(source.rows.length,0);assert.equal(source.attempts.size,0);
  assert.equal(target.attempts.get('stable'),attempt);assert.equal(target.attempts.get('stable')!.files,files);
  assert.equal(target.rows[0],failed);
  const committed={...failed,ext_msg_id:'server',delivery_state:'committed'};
  source.rows=[committed];target.attempts.delete('stable');
  await view.relocate(source,committed);
  assert.equal(fetched,1);assert.equal(target.rows.length,1);assert.equal(target.rows[0]!.ext_msg_id,'server');assert.equal(source.rows.length,0);
});

test('destructive controls invoke the shared hold contract instead of a click confirmation',()=>{
  type Options=HoldOptions & {onConfirm():void};
  let attached!:Options,calls=0;
  const win=window as Window & {WsHoldConfirm?:{attach(el:HTMLElement,opts:Options):void}};
  win.WsHoldConfirm={attach(_el,opts){attached=opts;}};
  try {
    const b=holdButton('delete',()=>calls++) as unknown as Node;
    assert.equal(attached.duration,undefined);
    assert.equal(attached.rejectText,undefined);
    b.onclick?.();assert.equal(calls,0);attached.onConfirm();assert.equal(calls,1);
    const duration=()=>500,rejectText=()=> 'localized warning';
    holdButton('interrupt',()=>calls++,{duration,rejectText});
    assert.equal(attached.duration,duration);
    assert.equal(attached.rejectText,rejectText);
    attached.onConfirm();assert.equal(calls,2);
  } finally { delete win.WsHoldConfirm; }
  assert.equal(holdButton('delete',()=>calls++).disabled,true);
});

test('refresh revalidates loaded history beyond 200 rows including old edits and tombstones',async()=>{
  const previous=Array.from({length:450},(_,i)=>message('m'+String(i).padStart(3,'0'),'', 'committed',i+1));
  const server=previous.filter((_,i)=>i!==0 && i!==8).map((m,i)=>i===6?{...m,text_md:'edited old row'}:m);
  server.push(message('new-450','','committed',451));
  const pending=message('pending:retry','retry','failed',452);
  const pane=Object.create(RoomPane.prototype) as RoomPane;let requests=0,renders=0;
  Object.assign(pane,{options:{plugin:'p',workspace:'w',room:folder('r'),caps:new Set(),api:{room:()=>'/room',call:async(path:string)=>{
    requests++;const q=new URL('http://localhost'+path).searchParams,before=q.get('before_sort_key');
    const rows=server.filter(m=>!before || m.sort_key<before),limit=Number(q.get('limit'));
    return {messages:rows.slice(-limit),has_more_older:rows.length>limit};
  }}},rows:[...previous,pending],attempts:new Map([['retry',{}]]),generation:new Generation(),disposed:false,
  timeline:{scrollHeight:100,scrollTop:5},list:{nodes:new Map([['existing',{}]])},older:{hidden:false},render:()=>renders++,settle:()=>{}});
  await pane.load();
  assert.equal(requests,3);assert.equal(renders,1);
  assert.equal(pane.rows.some(m=>m.ext_msg_id==='m000' || m.ext_msg_id==='m008'),false);
  assert.equal(pane.rows.find(m=>m.ext_msg_id==='m007')!.text_md,'edited old row');
  assert.equal(pane.rows.at(-1),pending);assert.equal(pane.rows.length,450);
});

test('drawer accents use the daemon palette and reject arbitrary CSS or prototype keys',()=>{
  assert.equal(drawerAccent('teal'),'#67d3dc');
  for(const value of ['#ff0000','red;display:none','constructor','toString',''])assert.equal(drawerAccent(value),'var(--wb-primary)');
});

test('approval removes the current keyed row after a save event replaces the clicked row',async()=>{
  let entered!:()=>void,release!:()=>void,removed!:()=>void;
  const started=new Promise<void>(resolve=>{entered=resolve;}),gate=new Promise<void>(resolve=>{release=resolve;}),gone=new Promise<void>(resolve=>{removed=resolve;});
  const api={call:async(path:string)=>{if(path.endsWith('/approve')){entered();await gate;}return {};}} as ChatAPI;
  const tray=new ProposalTray(api),p:Proposal={proposal_id:'proposal',plugin_id:'p',workspace_ext_id:'w',conversation_ext_id:'r',status:'draft_saved',mode:'draft',kind:'message',payload:{text_md:'draft'},proposer_label:'Agent',error_text:''};
  tray.update([p]);
  const clicked=tray.list.nodes.get(p.proposal_id)!.node as unknown as Node;
  clicked.children.find(n=>n.className==='ec-proposal-actions')!.children.find(n=>n.textContent==='js.extchat.approve')!.onclick!();
  await started;
  tray.update([{...p,payload:{text_md:'saved edit'}}]);
  const current=tray.list.nodes.get(p.proposal_id)!.node as unknown as Node;
  assert.notEqual(current,clicked);
  const remove=current.remove.bind(current);current.remove=()=>{remove();removed();};
  release();await gone;
  assert.equal(tray.list.nodes.size,0);assert.equal((tray.host as unknown as Node).children.length,0);
});

test('a delayed proposal query cannot restore a stale pending item after a newer result',async()=>{
  const answers:((value:{proposals:Proposal[]})=>void)[]=[],rendered:Proposal[][]=[];
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{options:{plugin:'p',workspace:'w',room:folder('r'),api:{call:()=>new Promise(resolve=>answers.push(resolve))}},proposalGeneration:new Generation(),disposed:false,tray:{update:(rows:Proposal[])=>rendered.push(rows)}});
  const old=pane.proposals(),latest=pane.proposals();
  answers[1]!({proposals:[]});await latest;
  answers[0]!({proposals:[{proposal_id:'stale',status:'draft_saved'} as Proposal]});await old;
  assert.deepEqual(rendered,[[]]);
});

test('exhausting cached pages keeps older history available until the adapter exhausts its cursor',async()=>{
  const pane=Object.create(RoomPane.prototype) as RoomPane;let pages=0,fetches=0;
  Object.assign(pane,{options:{plugin:'p',workspace:'w',room:folder('r'),caps:new Set(['sync_backfill']),api:{room:()=>'/room',call:async(path:string)=>{
    if(path.includes('/backfill')){fetches++;return {next_cursor:'',fetched:1};}
    pages++;return {messages:pages===1?[message('cached','','committed',2)]:pages===2?[]:[message('remote','','committed',1)],has_more_older:false};
  }}},rows:[message('latest','','committed',3)],attempts:new Map(),generation:new Generation(),disposed:false,backfillCursor:'',backfillExhausted:false,
  timeline:{scrollHeight:100,scrollTop:5},list:{nodes:new Map([['existing',{}]])},older:{hidden:false},render:()=>{},settle:()=>{}});
  await pane.load(true);assert.equal(pane.hasOlder,true);assert.equal(fetches,0);
  await pane.load(true);assert.equal(fetches,1);assert.equal(pane.rows[0]!.ext_msg_id,'remote');assert.equal(pane.hasOlder,false);
});


test('unnamed senders stay text and cannot open an unrelated directory profile',()=>{
  const visits:string[]=[],pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{options:{caps:new Set(),limits:{},ctx:{plugin:'p',mention:(id:string)=>visits.push(id)}},attempts:new Map()});
  for(const state of ['sending','failed','committed']){
    const row=pane.message({...message('pending','client',state),sender_ext_id:''}) as unknown as Node;
    const sender=row.children.find(n=>n.className==='ec-message-head')!.children[0]!;
    assert.equal(sender.tag,'span');assert.equal(sender.textContent,'js.extchat.you');assert.equal(sender.onclick,null);
  }
  const row=pane.message({...message('known'),sender_ext_id:'alice'}) as unknown as Node;
  row.children.find(n=>n.className==='ec-message-head')!.children[0]!.onclick!();assert.deepEqual(visits,['alice']);
  let requests=0;
  profile({call:()=>{requests++;}} as unknown as ChatAPI,'p','w','',new Set(['open_dm']),()=>{throw Error('unexpected DM');});
  assert.equal(requests,0,'empty profile ids cannot become a directory listing');
});


test('persisted HTML entities decode once, including Go apostrophe and quote escapes',()=>{
  assert.equal(unescapeText('&amp; &#39; &#34; &lt; &gt; &lt;wsext:mention user="u"&gt; &amp;lt;'),
    `& ' " < > <wsext:mention user="u"> &lt;`);
});

test('edit saves the original markup and punctuation without entity corruption',async()=>{
  const body=new Node('body');Object.assign(dom,{body});
  const create=dom.createElement;
  dom.createElement=(tag:string)=>Object.assign(new Node(tag),{showModal:()=>{},close:()=>{}});
  try {
    const pane=Object.create(RoomPane.prototype) as RoomPane;
    let saved:unknown;
    Object.assign(pane,{mutate:async(_m:Message,_s:string,method:string,payload:unknown)=>{assert.equal(method,'PATCH');saved=payload;}});
    pane.edit({...message('edit'),text_md:'&amp; &#39; &#34; &lt; &gt; &lt;wsext:mention user="u"&gt; &amp;lt;'});
    const dialog=body.children[0]!,input=dialog.children[0]!;
    const original=`& ' " < > <wsext:mention user="u"> &lt;`;
    assert.equal(input.value,original);dialog.children[1]!.onclick!();
    await Promise.resolve();assert.deepEqual(saved,{text_md:original});
  } finally {dom.createElement=create;}
});

const escapedPreview='&amp; &#39; &#34; &lt; &gt; &lt;wsext:mention user="u"&gt; &amp;lt;';
const plainPreview=unescapeText(escapedPreview);

test('chat quote decodes its preview while mail drafts preserve raw subjects',()=>{
  const composer=new Composer(new Set(),{},async()=>{},true);
  const m={...message('m'),plain_fallback:escapedPreview,mail_meta:{subject:escapedPreview,to:[]}};
  composer.quote(m);composer.mailReply(m);
  assert.equal(composer.context.firstElementChild!.textContent,plainPreview);
  assert.equal(composer.metaInputs.get('subject')!.value,escapedPreview);
});

test('mail rows decode previews and preserve raw subjects',()=>{
  const load=RoomPane.prototype.load,proposals=RoomPane.prototype.proposals;
  RoomPane.prototype.load=async()=>{};RoomPane.prototype.proposals=async()=>{};
  try {
    const view=new MailView({api:new ChatAPI(),plugin:'p',workspace:'w',caps:new Set(),limits:{},ctx:{plugin:'p',mention:()=>{},channel:()=>{},quote:()=>{}}});
    view.rooms=[{...folder('r'),display_name:'Room',topic:'Topic'}];const pane=view.getPane('r')!;
    pane.suspended=false;
    pane.rows=[{...message('m'),plain_fallback:escapedPreview,mail_meta:{subject:escapedPreview,to:[]}}];
    pane.render();
    const row=pane.mailList.children[0]!;
    assert.equal(row.children[0]!.textContent,escapedPreview);
    assert.equal(row.children[2]!.textContent,plainPreview);
    assert.equal(pane.mailBody.firstElementChild!.firstElementChild!.textContent,escapedPreview);
  } finally {RoomPane.prototype.load=load;RoomPane.prototype.proposals=proposals;}
});

test('search hits decode snippets and preserve raw subjects',async()=>{
  let complete!:()=>void;const done=new Promise<void>(resolve=>{complete=resolve;});
  const view=new SearchView({call:async()=>({hits:[{...message('m'),snippet:escapedPreview,mail_meta:{subject:escapedPreview,to:[]}}]})} as unknown as ChatAPI,'p','w',new Set(),()=>{});
  const host=view.host as unknown as Node,form=host.children[0]!,input=form.children[0]!.children[1]!;
  input.value='query';
  const results=host.children[2]!,insert=results.insertBefore.bind(results);
  results.insertBefore=(node,before)=>{insert(node,before);complete();};
  (form as unknown as HTMLFormElement).onsubmit!({preventDefault:()=>{}} as SubmitEvent);
  await done;assert.equal(results.firstElementChild!.textContent,escapedPreview+' · '+plainPreview);
});

test('drawer quote context decodes the persisted snippet once',()=>{
  const drawer=controller();
  Object.assign(drawer,{runtime:{limits:{},workspaces:[]},caps:new Set(['chat'])});
  drawer.showTab('chat');const view=drawer.views.get('chat') as ChatView;
  Object.assign(view,{pane:{rows:[{...message('m'),plain_fallback:escapedPreview}]}});
  assert.equal(view.options.ctx.snippet!('m'),plainPreview);
});

test('sender grouping respects sender, deletion, quote, day and five minute boundaries',()=>{
  const first={...message('a','','committed',new Date(2026,11,8,12).getTime()),sender_ext_id:'alice'};
  const next={...first,ext_msg_id:'b',ts_ms:first.ts_ms+300_000};
  assert.equal(groupedMessage(first,next),true);
  for(const row of [{...next,ts_ms:next.ts_ms+1},{...next,sender_ext_id:'bob'},{...next,deleted_at_ms:1},{...next,reply_to_ext_msg_id:'quote'}])assert.equal(groupedMessage(first,row),false);
  assert.equal(groupedMessage(undefined,next),false);
  const late={...first,ts_ms:new Date(2026,11,8,23,59).getTime()};
  assert.equal(groupedMessage(late,{...late,ts_ms:late.ts_ms+120_000}),false);
});
// Projects rows through a real keyed list and reports the display order as
// message ids, 'date' and 'new'.
const timeline=(rows:Message[],read?:Message)=>{
  const pane=Object.create(RoomPane.prototype) as RoomPane,host=new Node('div');
  Object.assign(pane,{options:{plugin:'p',workspace:'w',caps:new Set(),limits:{},ctx:{plugin:'p',mention:()=>{}}},rows,initialCursor:read?.ts_ms ?? 0,initialCursorID:read?.ext_msg_id ?? '',attempts:new Map(),retries:new Map(),list:new KeyedList(asElement(host))});
  pane.project();
  return {pane,host,order:host.children.map(n=>n.className==='ec-date-sep'?'date':n.className==='ec-new'?'new':n.dataset.message)};
};
const at=(id:string,day:number,hour:number,minute=0)=>message(id,'','committed',new Date(2026,11,day,hour,minute).getTime());

test('local day keys reject missing and unusable timestamps',()=>{
  for(const value of [undefined,null,NaN,Infinity,0,-1,9e15,''])assert.equal(localDayKey(value),'');
  assert.equal(localDayKey(new Date(2026,11,8,0,0).getTime()),'2026-12-08');
  assert.equal(localDayKey(new Date(2026,11,8,23,59,59,999).getTime()),'2026-12-08');
});
test('timeline dates the first message and each local day change only',()=>{
  const {host,order}=timeline([at('a',8,9),at('b',8,23,59),at('c',9,0),at('d',9,12)]);
  assert.deepEqual(order,['date','a','b','date','c','d']);
  const expected=(day:number)=>new Intl.DateTimeFormat(undefined,{year:'numeric',month:'long',day:'numeric',weekday:'short'}).format(new Date(2026,11,day,12));
  assert.deepEqual(host.children.filter(n=>n.className==='ec-date-sep').map(n=>n.textContent),[expected(8),expected(9)]);
});
test('timeline skips unusable timestamps without dating them or resetting the day',()=>{
  const bad=(id:string,ts:unknown)=>({...message(id),ts_ms:ts as number});
  const {host,order}=timeline([bad('nan',NaN),at('a',8,9),bad('missing',undefined),bad('zero',0),at('b',8,10)]);
  assert.deepEqual(order,['nan','date','a','missing','zero','b']);
  assert(!host.children.find(n=>n.className==='ec-date-sep')!.textContent.includes('Invalid Date'));
});
test('timeline follows display order when timestamps are not monotonic',()=>{
  const rows=[at('a',9,9),at('b',8,9),at('c',9,10)];
  const {pane,host,order}=timeline(rows);
  assert.deepEqual(order,['date','a','date','b','date','c']);
  const before=[...host.children];pane.project();
  assert.deepEqual(host.children,before);
});
test('date separators coexist with one unread divider directly before the first unread message',()=>{
  const rows=[at('a',8,9),at('b',8,10),at('c',9,9),at('d',9,10)];
  assert.deepEqual(timeline(rows,rows[0]).order,['date','a','new','b','date','c','d']);
  assert.deepEqual(timeline(rows,rows[1]).order,['date','a','b','date','new','c','d']);
});
test('message ids shaped like separator keys keep their own nodes and stay readable',()=>{
  const {pane,host,order}=timeline([at('date:a',8,9),at('a',9,9)]);
  assert.deepEqual(order,['date','date:a','date','a']);
  const before=[...host.children];
  pane.project();pane.project();
  assert.equal(host.children.length,before.length);
  before.forEach((node,i)=>assert.equal(host.children[i],node));
  Object.assign(pane,{timeline:new Node('div')});
  const inside=()=>new Node('div').getBoundingClientRect();
  const outside=()=>({...inside(),top:200,bottom:300,y:200});
  // One message node is in the viewport at a time, so the lookup has to land on
  // that node and not on a separator whose key shares its id text.
  for(const shown of ['date:a','a']){
    for(const node of before)node.getBoundingClientRect=node.dataset.message===shown?inside:outside;
    assert.equal(pane.visibleMessage()?.ext_msg_id,shown);
  }
  for(const node of before)node.getBoundingClientRect=node.className==='ec-date-sep'?inside:outside;
  assert.equal(pane.visibleMessage(),undefined);
});
test('date separators follow backfill and removal while message nodes stay alive',()=>{
  const [a,b,c,d]=[at('a',8,9),at('b',8,10),at('c',9,9),at('d',9,10)] as const;
  const {pane,host,order}=timeline([b,c,d]);
  assert.deepEqual(order,['date','b','date','c','d']);
  const node=(id:string)=>host.children.find(n=>n.dataset.message===id)!;
  const shown=()=>host.children.map(n=>n.className==='ec-date-sep'?'date':n.dataset.message);
  const separators=()=>host.children.filter(n=>n.className==='ec-date-sep').length;
  const kept={b:node('b'),c:node('c'),d:node('d')};
  pane.rows=[a,b,c,d];pane.project();
  assert.deepEqual(shown(),['date','a','b','date','c','d']);
  assert.equal(separators(),2);
  assert.equal(node('b'),kept.b);assert.equal(node('c'),kept.c);assert.equal(node('d'),kept.d);
  const first=node('a');
  pane.rows=[a,b,d];pane.project();
  assert.deepEqual(shown(),['date','a','b','date','d']);
  assert.equal(separators(),2);
  assert.equal(node('a'),first);assert.equal(node('b'),kept.b);assert.equal(node('d'),kept.d);
});

test('enriched sender names replace external ids and continuation headers omit sender',()=>{
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{options:{plugin:'test',workspace:'test',caps:new Set(),limits:{},ctx:{plugin:'test',mention:()=>{}}}});
  const m={...message('name'),sender_ext_id:'raw-id',sender_display_name:'Alice Example'};
  const first=pane.message(m) as unknown as Node,second=pane.message(m,true) as unknown as Node;
  assert(first.textContent.includes('Alice Example'));
  assert(!first.textContent.includes('raw-id'));
  assert(!second.textContent.includes('Alice Example'));
});

test('room sidebar presents name and sender preview on separate lines',()=>{
  const view=Object.create(ChatView.prototype) as ChatView;
  const host=new Node('aside');
  Object.assign(view,{options:{plugin:'p',caps:new Set(['chat','channels'])},list:new KeyedList<Conversation>(asElement(host)),empty:new Node('p'),filters:new Node('div'),selected:'room',panes:new Map()});
  view.update([{conversation_ext_id:'room',kind:'channel_public',display_name:'Team',last_message_preview:'Ready',last_message_sender_name:'Alice',unread_count:3} as Conversation]);
  const row=host.children[0]!,text=row.children.find(n=>n.className==='ec-room-text')!;
  assert.equal(text.children[0]!.textContent,'# Team');
  assert.equal(text.children[1]!.textContent,'Alice: Ready3');
});

test('quick filters compose with text search and newest-first ordering',()=>{
  const room=(id:string,kind:string,ts:number,unread=0):Conversation=>({conversation_ext_id:id,display_name:id,kind,last_message_ts_ms:ts,unread_count:unread} as Conversation);
  const rows=[room('old','dm',1),room('team','channel_public',3,2),room('alice','dm',2,1),room('group','mpim',4)];
  assert.deepEqual(filterRooms(rows,'all').map(c=>c.conversation_ext_id),['group','team','alice','old']);
  assert.deepEqual(filterRooms(rows,'unread').map(c=>c.conversation_ext_id),['team','alice']);
  assert.deepEqual(filterRooms(rows,'dm','ali').map(c=>c.conversation_ext_id),['alice']);
  assert.deepEqual(filterRooms(rows,'channel').map(c=>c.conversation_ext_id),['team']);
  assert.deepEqual(filterRooms(rows,'channel','missing'),[]);
  assert.equal(filterRooms([{...rows[0]!,last_activity_ts_ms:5},...rows.slice(1)],'all')[0]!.conversation_ext_id,'old');
});
test('self messages retain the left-aligned message structure with a tonal class',()=>{
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{options:{plugin:'p',workspace:'w',caps:new Set(),limits:{},ctx:{plugin:'p'}}});
  const row=pane.message({...message('self'),sender_ext_id:'me',sender_display_name:'Me',sender_is_self:true}) as unknown as Node;
  assert(row.className.split(' ').includes('ec-msg-self'));
  assert.equal(row.children[0]!.className,'ec-initial');
  assert.equal(row.children[1]!.className,'ec-message-head');
});
test('detail mode follows actual drawer width and switches exactly at 1100px',async()=>{
  assert.equal(detailMode(780),'overlay');assert.equal(detailMode(1099),'overlay');
  assert.equal(detailMode(1100),'split');assert.equal(detailMode(1180),'split');
  const drawer=controller();let settles=0;
  drawer.views.set('chat',Object.assign(Object.create(ChatView.prototype) as ChatView,{pane:{settle:()=>{settles++;}},setNarrow:()=>{}}));
  Object.assign(drawer,{active:true,running:true});
  drawer.resize(1099);assert.equal(drawer.root.dataset.detailMode,'overlay');assert.equal(settles,0);
  drawer.resize(1100);assert.equal(drawer.root.dataset.detailMode,'split');assert.equal(drawer.root.dataset.width,'1100');
  assert.equal(settles,1,'growing into split mode uncovers and re-settles the room');
  drawer.resize(1180);assert.equal(settles,1);
  const css=await readFile(new URL('../../../internal/wsdashboard/assets/ext-chat-drawer.css',import.meta.url),'utf8');
  assert(css.includes('.ec-sheet[data-detail-mode=split] .ec-detail'));
});

const findNode=(root:Node,pred:(n:Node)=>boolean):Node=>{const stack=[root];while(stack.length){const n=stack.pop()!;if(pred(n))return n;stack.push(...n.children);}throw Error('node not found');};
const armSignal=()=>{let fire!:()=>void;const promise=new Promise<void>(resolve=>{fire=resolve;});return {promise,fire};};

test('covering detail panels block mark-read until the last cover is gone',async()=>{
  if(!('HTMLElement' in globalThis))Object.defineProperty(globalThis,'HTMLElement',{value:class {},configurable:true});
  assert.equal(detailOccludes('overlay',true),true);
  assert.equal(detailOccludes('overlay',false),false);
  assert.equal(detailOccludes('split',true),false);
  const marks:string[]=[];
  const drawer=new Node('section');drawer.dataset.detailMode='overlay';drawer.setAttribute('open','');drawer.setAttribute('id','ecdrawer');
  const viewSlot=new Node('div');viewSlot.className='ec-view-slot';drawer.append(viewSlot);dom.body.append(drawer);
  const rectNode={getBoundingClientRect:()=>({top:10,bottom:50})};
  const nodes=new Map<string,unknown>([['msg:m2',{node:rectNode,signature:''}],['msg:m3',{node:rectNode,signature:''}],['msg:m4',{node:rectNode,signature:''}],['msg:m5',{node:rectNode,signature:''}],['msg:m6',{node:rectNode,signature:''}]]);
  const paneHost=new Node('section');viewSlot.append(paneHost);
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{
    disposed:false,cursor:new ReadCursor(10,'m1'),
    rows:[{...message('m2','','committed',20),sender_ext_id:'alice'}],
    host:asElement(paneHost),
    timeline:{getBoundingClientRect:()=>({top:0,bottom:100})},
    list:{nodes},
    error:new Node('div'),
    options:{plugin:'p',workspace:'w',thread:undefined,room:{conversation_ext_id:'r'},api:{room:(_p:string,c:string)=>'/room/'+c,call:async(path:string)=>{marks.push(path);return {};}}},
  });
  const incoming=(id:string,ts:number)=>{pane.rows=[{...message(id,'','committed',ts),sender_ext_id:'alice'}];};
  const closedEvents:Event[]=[];
  drawer.addEventListener('ec-detail-closed',e=>{closedEvents.push(e);});
  const openPanel=(parent:Node,title:string)=>detailPanel(parent as unknown as HTMLElement,title);
  // Members in room A, then a room switch detaches the panel without close():
  // returning to A must not stay falsely occluded (CHAT-R2-01).
  const contentA=new Node('div');viewSlot.append(contentA);
  openPanel(contentA,'Members');
  await pane.markVisible();
  assert.deepEqual(marks,[] as string[],'members overlay blocks mark-read');
  contentA.replaceChildren();
  await pane.markVisible();
  assert.equal(marks.length,1,'room-switch detachment exposes the timeline again');
  // Profile overlay from the timeline (CHAT-R1-01): blocks in overlay, not in split.
  incoming('m3',30);
  const profilePanel=openPanel(viewSlot,'Profile');
  await pane.markVisible();
  assert.equal(marks.length,1,'profile overlay blocks mark-read');
  drawer.dataset.detailMode='split';
  await pane.markVisible();
  assert.equal(marks.length,2,'split presentation does not suppress mark-read');
  drawer.dataset.detailMode='overlay';
  incoming('m4',40);
  await pane.markVisible();
  assert.equal(marks.length,2,'overlay again blocks mark-read');
  profilePanel.close();
  assert(closedEvents.some(e=>e.type==='ec-detail-closed' && e.bubbles),'closing the final cover announces ec-detail-closed');
  await pane.markVisible();
  assert.equal(marks.length,3,'closing the profile settles and marks read');
  // Stacked covers: closing one while another remains keeps blocking.
  incoming('m5',50);
  const first=openPanel(viewSlot,'Thread');
  const second=openPanel(viewSlot,'Profile');
  first.close();
  await pane.markVisible();
  assert.equal(marks.length,3,'one remaining cover still blocks mark-read');
  second.close();
  await pane.markVisible();
  assert.equal(marks.length,4,'closing the last cover unblocks mark-read');
  drawer.remove();
});

test('restored cached thread still covers its room after switching away and back (CHAT-R3-COR-01)',async()=>{
  const marks:string[]=[];
  let markSignal=armSignal();
  const api={room:(_p:string,c:string)=>'/room/'+c,plugin:(id:string)=>'/plugins/'+id,call:async(path:string)=>{if(path.includes('/mark-read')){marks.push(path);markSignal.fire();}return {};}};
  // The controller's own root listens for the bubbling ec-detail-closed.
  const drawerClient=controller(),drawerNode=drawerClient.root as unknown as Node,viewSlot=drawerClient.viewSlot as unknown as Node;
  drawerClient.main.append(drawerClient.viewSlot);dom.body.append(drawerNode);
  const content=new Node('div');viewSlot.append(content);
  const rectNode={getBoundingClientRect:()=>({top:10,bottom:50})};
  const makePane=(roomId:string)=>{
    const pane=Object.create(RoomPane.prototype) as RoomPane;
    const nodes=new Map<string,unknown>();
    for(const id of ['m2','m3','m4','m5'])nodes.set('msg:'+id,{node:rectNode,signature:''});
    Object.assign(pane,{disposed:false,settleTimer:0,generation:new Generation(),proposalGeneration:new Generation(),scroll:new ScrollMemory(),retries:new Map(),threads:new Map(),cursor:new ReadCursor(10,'m1'),rows:[] as Message[],host:asElement(new Node('section')),threadHost:asElement(new Node('aside')),threadPane:null,timeline:{getBoundingClientRect:()=>({top:0,bottom:100})},list:{nodes},error:new Node('div'),load:async()=>{},proposals:async()=>{},options:{plugin:'p',workspace:'w',thread:undefined,room:{conversation_ext_id:roomId},api}});
    return pane;
  };
  const paneA=makePane('room-a'),paneB=makePane('room-b');
  const roomA={conversation_ext_id:'room-a',kind:'channel_public',display_name:'A'} as unknown as Conversation;
  const roomB={conversation_ext_id:'room-b',kind:'channel_public',display_name:'B'} as unknown as Conversation;
  const view=Object.create(ChatView.prototype) as ChatView;
  Object.assign(view,{content:asElement(content),panes:new Map([['room-a',paneA],['room-b',paneB]]),pane:null,selected:'',rooms:[roomA,roomB],options:{api,plugin:'p',workspace:'w',selected:()=>{}},renderRooms:()=>{}});
  drawerClient.views.set('chat',view);
  try{
    view.pick('room-a');
    const stubThread=Object.create(RoomPane.prototype) as RoomPane;
    Object.assign(stubThread,{dispose:()=>{},setActive:()=>{}});
    paneA.threadPane=stubThread;
    const threadPanel=detailPanel(asElement(content),'js.extchat.thread',()=>{paneA.threadPane?.dispose();paneA.threadPane=null;},paneA.threadHost);
    paneA.rows=[{...message('m2','','committed',20),sender_ext_id:'alice'}];
    await paneA.markVisible();
    assert.deepEqual(marks,[] as string[],'open thread covers room A in overlay');
    view.pick('room-b');
    paneB.rows=[{...message('m2','','committed',20),sender_ext_id:'alice'}];
    await paneB.markVisible();
    assert.deepEqual(marks,['/room/room-b/mark-read'],'room B is not covered by room A detached thread');
    view.pick('room-a');
    paneA.rows=[{...message('m3','','committed',30),sender_ext_id:'alice'}];
    await paneA.markVisible();
    assert.equal(marks.length,1,'restored cached thread covers room A again');
    markSignal=armSignal();
    threadPanel.close();
    await markSignal.promise;
    assert.deepEqual(marks,['/room/room-b/mark-read','/room/room-a/mark-read'],'closing the restored thread settles through bubbling ec-detail-closed');
    const stubThread2=Object.create(RoomPane.prototype) as RoomPane;
    Object.assign(stubThread2,{dispose:()=>{},setActive:()=>{}});
    paneA.threadPane=stubThread2;
    const threadPanel2=detailPanel(asElement(content),'js.extchat.thread',()=>{paneA.threadPane?.dispose();paneA.threadPane=null;},paneA.threadHost);
    drawerNode.dataset.detailMode='split';
    paneA.rows=[{...message('m4','','committed',40),sender_ext_id:'alice'}];
    await paneA.markVisible();
    assert.equal(marks.length,3,'split presentation does not suppress mark-read behind the restored thread');
    threadPanel2.close();
  }finally{
    drawerNode.remove();
  }
});

test('profile close settles through the bubbling ec-detail-closed listener; stacked covers block until the last closes (CHAT-R3-TEST-01)',async()=>{
  const marks:string[]=[];
  let markSignal=armSignal();
  let settleSignal=armSignal();
  const api={room:(_p:string,c:string)=>'/room/'+c,plugin:(id:string)=>'/plugins/'+id,call:async(path:string)=>{if(path.includes('/mark-read')){marks.push(path);markSignal.fire();}if(path.includes('/users'))return {users:[{ext_user_id:'u1',display_name:'Alice',title:'Eng',department:'Engineering',email:'alice@example.com',handle:'alice'}]};return {};}};
  // The controller's own root listens for the bubbling ec-detail-closed.
  const drawerClient=controller(),drawerNode=drawerClient.root as unknown as Node,viewSlot=drawerClient.viewSlot as unknown as Node;
  drawerClient.main.append(drawerClient.viewSlot);dom.body.append(drawerNode);
  const rectNode={getBoundingClientRect:()=>({top:10,bottom:50})};
  const nodes=new Map<string,unknown>();
  for(const id of ['m2','m3','m4','m5'])nodes.set('msg:'+id,{node:rectNode,signature:''});
  const pane=Object.create(RoomPane.prototype) as RoomPane;
  Object.assign(pane,{disposed:false,settleTimer:0,cursor:new ReadCursor(10,'m1'),rows:[] as Message[],host:asElement(new Node('section')),timeline:{getBoundingClientRect:()=>({top:0,bottom:100})},list:{nodes},error:new Node('div'),options:{plugin:'p',workspace:'w',thread:undefined,room:{conversation_ext_id:'room-a'},api}});
  viewSlot.append(pane.host as unknown as Node);
  let settleCalls=0;
  Object.assign(pane,{settle:()=>{settleCalls++;settleSignal.fire();RoomPane.prototype.settle.call(pane);}});
  const view=Object.create(ChatView.prototype) as ChatView;
  Object.assign(view,{pane,selected:'room-a'});
  drawerClient.views.set('chat',view);
  try{
    profile(api as unknown as ChatAPI,'p','w','u1',new Set(),()=>{},drawerClient.viewSlot);
    for(let i=0;i<8;i++)await Promise.resolve();
    const panelHost=viewSlot.children.find(n=>n.dataset.ecDetailPanel==='1');
    assert(panelHost,'profile mounts a marked detail panel in .ec-view-slot');
    const panelHostNode=panelHost!;
    pane.rows=[{...message('m2','','committed',20),sender_ext_id:'alice'}];
    await pane.markVisible();
    assert.deepEqual(marks,[] as string[],'profile overlay blocks mark-read');
    drawerNode.dataset.detailMode='split';
    await pane.markVisible();
    assert.equal(marks.length,1,'split presentation does not suppress mark-read behind profile');
    drawerNode.dataset.detailMode='overlay';
    pane.rows=[{...message('m3','','committed',30),sender_ext_id:'alice'}];
    await pane.markVisible();
    assert.equal(marks.length,1,'overlay again blocks mark-read behind profile');
    const dismiss=findNode(panelHostNode,n=>n.tag==='button'&&n.className.includes('ec-detail-close'));
    markSignal=armSignal();settleSignal=armSignal();const settlesBefore=settleCalls;
    (dismiss as unknown as {onclick:()=>void}).onclick!();
    await settleSignal.promise;
    assert.equal(settleCalls,settlesBefore+1,'bubbling ec-detail-closed reached the drawer listener');
    await markSignal.promise;
    assert.equal(marks.length,2,'closing profile settles and marks read without a manual markVisible');
    pane.rows=[{...message('m4','','committed',40),sender_ext_id:'alice'}];
    const first=detailPanel(asElement(viewSlot),'Thread');
    const second=detailPanel(asElement(viewSlot),'Profile');
    await pane.markVisible();
    assert.equal(marks.length,2,'stacked covers block mark-read');
    settleSignal=armSignal();
    first.close();
    await settleSignal.promise;
    await pane.markVisible();
    assert.equal(marks.length,2,'one remaining cover still blocks after its close event reached the listener');
    markSignal=armSignal();settleSignal=armSignal();
    second.close();
    await settleSignal.promise;
    await markSignal.promise;
    assert.equal(marks.length,3,'closing the final cover settles and marks read');
  }finally{
    drawerNode.remove();
  }
});

test('org search filters the retained snapshot without per-keystroke RPCs',async()=>{
  const calls:string[]=[];
  const fixture={nodes:[{org_node_ext_id:'eng',parent_org_node_ext_id:'',display_name:'Engineering',member_count:1},{org_node_ext_id:'qa',parent_org_node_ext_id:'eng',display_name:'Ops',member_count:1}],users:[{ext_user_id:'u1',display_name:'Alice',department:'Engineering',org_node_ext_id:'eng'},{ext_user_id:'u2',display_name:'Bob',department:'Support',org_node_ext_id:'qa'}],fallback_mode:''};
  const api={call:async(path:string)=>{calls.push(path);return fixture;},plugin:(id:string)=>'/plugins/'+id};
  const view=new ContactsOrgView(api as unknown as ChatAPI,'p','w',new Set(),true,()=>{});
  const host=view.host as unknown as Node;
  const list=findNode(host,n=>n.className.includes('ec-scroll'));
  let render=armSignal();
  const origAppend=list.append.bind(list);
  list.append=(...nodes:Node[])=>{origAppend(...nodes);render.fire();};
  await render.promise;
  assert.equal(calls.length,1);
  assert(!calls[0]!.includes('refresh=true'),'initial snapshot load never passively refreshes');
  assert(list.textContent.includes('Alice') && list.textContent.includes('Bob'));
  const input=findNode(host,n=>n.tag==='input' && (n as unknown as {type?:string}).type==='search');
  const type=(value:string)=>{input.value=value;(input as unknown as HTMLInputElement).oninput!({} as InputEvent);};
  for(const value of ['A','Al','Ali']){type(value);assert.equal(calls.length,1,`typing ${JSON.stringify(value)} must not re-fetch the org tree`);}
  assert(list.textContent.includes('Alice'));
  assert(!list.textContent.includes('Bob'),'non-matching entries are excluded while filtering');
  type('');
  assert(list.textContent.includes('Alice') && list.textContent.includes('Bob'),'clearing restores every snapshot entry');
  assert.equal(calls.length,1);
  render=armSignal();
  const refresh=findNode(host,n=>n.tag==='button' && n.textContent==='js.extchat.refresh');
  (refresh as unknown as {onclick:()=>void}).onclick!();
  assert.equal(calls.length,2,'explicit refresh refetches exactly once');
  assert(calls[1]!.includes('refresh=true'),'explicit refresh uses native refresh');
  await render.promise;
  view.dispose();
  assert.equal(view.disposed,true);
});

test('list search pending requests: supersession aborts and late responses never render',async()=>{
  const calls:{path:string;signal?:AbortSignal}[]=[];
  const pending:{resolve:(v:unknown)=>void}[]=[];
  let nextCall=armSignal();
  const api={call:(path:string,_method?:string,_body?:unknown,signal?:AbortSignal)=>{calls.push({path,signal});nextCall.fire();return new Promise<unknown>(resolve=>{pending.push({resolve});});},plugin:(id:string)=>'/plugins/'+id};
  const view=new ContactsOrgView(api as unknown as ChatAPI,'p','w',new Set(),false,()=>{});
  const host=view.host as unknown as Node;
  const list=findNode(host,n=>n.className.includes('ec-scroll'));
  let rendered=armSignal();
  const origInsert=list.insertBefore.bind(list);
  list.insertBefore=(node:Node,before:Node|null)=>{origInsert(node,before);rendered.fire();};
  const drain=async()=>{for(let i=0;i<8;i++)await Promise.resolve();};
  assert.equal(calls.length,1,'initial request is pending');
  const input=findNode(host,n=>n.tag==='input' && (n as unknown as {type?:string}).type==='search');
  const type=(value:string)=>{input.value=value;(input as unknown as HTMLInputElement).oninput!({} as InputEvent);};
  // Supersession while request 1 is still pending: typing (debounced) starts
  // request 2, which must abort request 1 before either resolves.
  nextCall=armSignal();
  type('a');type('al');type('ali');
  await nextCall.promise;
  assert.equal(calls.length,2,'three keystrokes coalesce into one dispatched request');
  assert(calls[1]!.path.includes('q=ali'));
  assert.equal(calls[0]!.signal?.aborted,true,'request 2 aborts the still-pending request 1');
  pending[1]!.resolve({users:[{ext_user_id:'u9',display_name:'Alicia',department:'Engineering'}]});
  await rendered.promise;
  assert(list.textContent.includes('Alicia'));
  pending[0]!.resolve({users:[{ext_user_id:'u0',display_name:'Stale',department:'Engineering'}]});
  await drain();
  assert(list.textContent.includes('Alicia') && !list.textContent.includes('Stale'),'late stale response does not overwrite rendered rows');
  // Disposal while request 3 is pending: abort fires, late response renders nothing.
  nextCall=armSignal();
  type('zz');
  await nextCall.promise;
  assert.equal(calls.length,3);
  view.dispose();
  assert.equal(calls[2]!.signal?.aborted,true,'dispose aborts the still-pending request');
  pending[2]!.resolve({users:[{ext_user_id:'u5',display_name:'Disposed',department:'Engineering'}]});
  await drain();
  assert(list.textContent.includes('Alicia') && !list.textContent.includes('Disposed'),'late response after dispose renders nothing');
});

test('muted room indicator consumes the backend is_muted field',()=>{
  const view=Object.create(ChatView.prototype) as ChatView;
  const host=new Node('aside');
  Object.assign(view,{options:{plugin:'p',caps:new Set(['chat','channels'])},list:new KeyedList<Conversation>(asElement(host)),empty:new Node('p'),filters:new Node('div'),selected:'room',panes:new Map(),filter:'all',searchText:''});
  const room=(extra:Record<string,unknown>):Conversation=>({conversation_ext_id:'room',kind:'channel_public',display_name:'Team',unread_count:0,...extra} as Conversation);
  const topText=()=>{const row=host.children[0]!,text=row.children.find(n=>n.className==='ec-room-text')!;return text.children[0]!.textContent;};
  view.update([room({is_muted:true})]);
  assert(topText().includes('◇'),'muted rooms show the muted indicator');
  view.update([room({is_muted:false})]);
  assert(!topText().includes('◇'),'unmuted rooms show no muted indicator');
});

test('user directory cache is bounded, capped across workspaces, and releasable',async()=>{
  const dir=userDirectory('cap-plugin','cap-ws');
  for(let i=0;i<userDirectoryCap+5;i++)dir.set('u'+i,{ext_user_id:'u'+i,display_name:'U'+i});
  assert.equal(dir.size,userDirectoryCap);
  assert.equal(dir.has('u0'),false);
  assert.equal(dir.has('u5'),true);
  dir.set('u5',{ext_user_id:'u5',display_name:'U5 again'});
  dir.set('fresh',{ext_user_id:'fresh',display_name:'Fresh'});
  assert.equal(dir.has('u5'),true,'recently written entries survive eviction');
  assert.equal(dir.has('u6'),false);
  releaseUserDirectory('cap-plugin','cap-ws');
  assert.equal(userDirectory('cap-plugin','cap-ws').size,0);
  // Outer workspace map is bounded too: the oldest workspace key is evicted.
  for(let i=0;i<userDirectoryWorkspaceCap+1;i++)userDirectory('outer-plugin','ws-'+i).set('u',{ext_user_id:'u',display_name:'U'});
  assert.equal(userDirectory('outer-plugin','ws-0').size,0,'oldest departed workspace key is evicted');
  assert.equal(userDirectory('outer-plugin','ws-'+userDirectoryWorkspaceCap).size,1);
  // Which target may release a shared key is covered by hub.test.ts.
});

test('cold org snapshot is single-flight and passive loads never refresh natively',async()=>{
  const calls:{path:string;signal?:AbortSignal}[]=[];
  const pending:{resolve:(v:unknown)=>void}[]=[];
  const api={call:(path:string,_method?:string,_body?:unknown,signal?:AbortSignal)=>{calls.push({path,signal});return new Promise<unknown>(resolve=>{pending.push({resolve});});},plugin:(id:string)=>'/plugins/'+id};
  const view=new ContactsOrgView(api as unknown as ChatAPI,'p','w',new Set(),false,()=>{});
  const host=view.host as unknown as Node;
  const listRoot=findNode(host,n=>n.className.includes('ec-scroll'));
  let rendered=armSignal();
  const origInsert=listRoot.insertBefore.bind(listRoot);
  listRoot.insertBefore=(node:Node,before:Node|null)=>{origInsert(node,before);rendered.fire();};
  pending.shift()!.resolve({users:[{ext_user_id:'u1',display_name:'Alice',department:'Engineering'}]});
  await rendered.promise;
  assert.equal(calls.length,1,'initial list request settled');
  const remote=findNode(host,n=>n.tag==='input' && (n as unknown as {type?:string}).type==='checkbox');
  (remote as unknown as {checked:boolean}).checked=true;
  rendered=armSignal();
  const origAppend=listRoot.append.bind(listRoot);
  listRoot.append=(...nodes:Node[])=>{origAppend(...nodes);if(nodes.length)rendered.fire();};
  const orgTab=findNode(host,n=>n.tag==='button' && n.textContent==='js.extchat.org');
  (orgTab as unknown as {onclick:()=>void}).onclick!();
  assert.equal(calls.length,2,'switching to Org Tree starts the cold snapshot request');
  assert(calls[1]!.path.includes('/org-tree'));
  assert(!calls[1]!.path.includes('refresh=true'),'passive switch never carries remote.checked into refresh=true');
  const input=findNode(host,n=>n.tag==='input' && (n as unknown as {type?:string}).type==='search');
  for(const value of ['A','Al','Ali']){input.value=value;(input as unknown as HTMLInputElement).oninput!({} as InputEvent);assert.equal(calls.length,2,'typing during the pending snapshot dispatches no extra org-tree request');}
  pending.shift()!.resolve({nodes:[{org_node_ext_id:'eng',parent_org_node_ext_id:'',display_name:'Engineering',member_count:1},{org_node_ext_id:'ops',parent_org_node_ext_id:'eng',display_name:'Ops',member_count:1}],users:[{ext_user_id:'u1',display_name:'Alice',department:'Engineering',org_node_ext_id:'eng'},{ext_user_id:'u2',display_name:'Bob',department:'Support',org_node_ext_id:'ops'}],fallback_mode:''});
  await rendered.promise;
  assert(listRoot.textContent.includes('Alice') && !listRoot.textContent.includes('Bob'),'the single pending snapshot renders filtered to the latest query');
  rendered=armSignal();
  const refresh=findNode(host,n=>n.tag==='button' && n.textContent==='js.extchat.refresh');
  (refresh as unknown as {onclick:()=>void}).onclick!();
  assert.equal(calls.length,3,'explicit refresh dispatches one more request');
  assert(calls[2]!.path.includes('refresh=true'),'explicit refresh uses native refresh');
  pending.shift()!.resolve({nodes:[{org_node_ext_id:'eng',parent_org_node_ext_id:'',display_name:'Engineering',member_count:1}],users:[{ext_user_id:'u1',display_name:'Alice',department:'Engineering',org_node_ext_id:'eng'}],fallback_mode:''});
  await rendered.promise;
  view.dispose();
});
