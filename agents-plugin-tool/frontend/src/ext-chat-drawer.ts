import { unescapeText } from './ext-chat/wsext-render.ts';
import { ChatAPI, button, el, field, holdButton, icon, eventNames, query, releaseDepartedUserDirectories, releaseUserDirectory, report, tr } from './ext-chat/api.ts';
import type { Challenge, Conversation, Drawer, LiveEvent, Plugin, Runtime } from './ext-chat/api.ts';
import { drawerAccent, tabs } from './ext-chat/capabilities.ts';
import type { Tab } from './ext-chat/capabilities.ts';
import { detailMode, eventWork, KeyedList } from './ext-chat/state.ts';
import { rail } from './ext-chat/rail.ts';
import { ChatView } from './ext-chat/chat-view.ts';
import { MailView } from './ext-chat/mail-view.ts';
import { ContactsOrgView, profile } from './ext-chat/contacts-org-view.ts';
import { SearchView } from './ext-chat/search-view.ts';
import { accentSelect, AddPopover } from './ext-chat/popover-add.ts';
import type { HostBridge } from './ext-chat/popover-add.ts';
import type { RenderContext } from './ext-chat/wsext-render.ts';

type View=ChatView|MailView|ContactsOrgView|SearchView;
type ExtWindow=Window & {WsExtChatHost?:HostBridge;WsExtChat?:{close():void}};
const win=window as ExtWindow;
const statusKeys:Record<string,string>={connected:"js.extchat.online",syncing:"js.extchat.connecting",rate_limited:"js.extchat.offline",reauth_required:"js.extchat.reauth",running:"js.extchat.online",ready:"js.extchat.online",authenticated:"js.extchat.online",stopped:"js.extchat.stopped",error:"js.extchat.offline",failed:"js.extchat.offline",starting:"js.extchat.connecting",needs_auth:"js.extchat.reauth",pending:"js.extchat.reauth",unauthenticated:"js.extchat.reauth"};
export class DrawerClient {
  readonly api:ChatAPI;readonly sheet=el('section','tk tk-drawer ec-drawer');readonly handles:HTMLElement;readonly keyed:KeyedList<Drawer>;
  readonly header=el('header','ec-header');readonly main=el('div','ec-main');readonly viewSlot=el('div','ec-view-slot');readonly error=el('div','ec-error');
  readonly add:AddPopover;readonly views=new Map<Tab,View>();
  drawers:Drawer[]=[];plugins:Plugin[]=[];active:Drawer|null=null;runtime:Runtime|null=null;workspace='';tab:Tab='chat';caps=new Set<string>();rooms:Conversation[]=[];
  generation=0;signature='';queued=false;flushing=false;needsList=false;needsRuntime=false;needsRooms=false;needsMessages=false;needsProposals=false;source:EventSource|null=null;
  readonly ephemeral=new Map<string,{text:string;expires:number;room:string}>();ephemeralTimer=0;
  constructor(handles:HTMLElement,api=new ChatAPI()){
    this.api=api;this.handles=handles;this.keyed=new KeyedList<Drawer>(el('span','ec-handles'));
    this.handles.insertBefore(this.keyed.host,document.getElementById('tkadd'));
    this.sheet.id='ecdrawer';this.sheet.setAttribute('aria-label',tr("js.extchat.client"));
    const inner=el('div','tk-dr-in'),clip=el('div','tk-dr-clip'),body=el('div','tk-dr-sheet ec-sheet');
    body.append(this.header,this.error,this.main);clip.append(body);this.resize(clip);inner.append(clip);this.sheet.append(inner);document.body.append(this.sheet);
    this.add=new AddPopover(api,()=>this.plugins,d=>{void this.reload().then(()=>this.open(d.drawer_id));},()=>win.WsExtChatHost);
    this.ensureAdd();
    document.addEventListener('click',e=>{
      const target=e.target instanceof Element?e.target:null;
      const add=target?.closest('#tkadd');if(add){e.preventDefault();e.stopImmediatePropagation();this.add.toggle(add as HTMLElement);return;}
      if(!target?.closest('#ec-add-popover'))this.add.close();
      if(this.active && !target?.closest('#ecdrawer,#tkhandles,.ec-dialog') && !document.querySelector('dialog.ec-dialog[open]'))this.close();
    },true);
    this.sheet.addEventListener('ec-detail-closed',()=>{this.currentRoom()?.settle();});
    document.addEventListener('keydown',e=>{if(e.key==='Escape' && !document.querySelector('dialog[open]')){const panels=this.sheet.querySelectorAll<HTMLButtonElement>('.ec-detail-close');const close=panels[panels.length-1];if(close){e.preventDefault();close.click();return;}this.add.close();this.close();}});
    document.addEventListener('tk:drawer-open',e=>{if((e as CustomEvent).detail?.extChat!==true)this.close();});
    document.addEventListener('ws:drawer-open',e=>{if((e as CustomEvent).detail?.extChat!==true)this.close();});
    const fit=new ResizeObserver(entries=>{for(const entry of entries)if(entry.target===clip){const mode=detailMode(entry.contentRect.width);if(this.sheet.dataset.detailMode!==mode){this.sheet.dataset.detailMode=mode;if(mode==='split')this.currentRoom()?.settle();}}if(this.active)this.geometry();});fit.observe(clip);
    const top=document.querySelector('.dwrap > .top'),boundary=document.getElementById('composer');if(top)fit.observe(top);if(boundary)fit.observe(boundary);
    window.addEventListener('pagehide',()=>fit.disconnect(),{once:true});
    window.addEventListener('resize',()=>this.geometry());document.addEventListener('visibilitychange',()=>{if(!document.hidden && this.active){this.currentRoom()?.settle();}});
    win.WsExtChat={close:()=>{this.add.close();this.close();}};
    void this.reload();this.connect();
  }
  resize(clip:HTMLElement):void{
    const key='ws.extchat.drawerWidth',handle=el('div','ec-resize-handle');
    handle.setAttribute('role','separator');handle.setAttribute('aria-orientation','vertical');
    handle.setAttribute('aria-label',tr("js.extchat.client"));handle.tabIndex=0;
    let width=780,startX=0,startWidth=0,pointer:number|null=null;
    const apply=(w:number,persist=false):void=>{width=Math.max(480,Math.min(w,1180,window.innerWidth-260));this.sheet.style.setProperty('--ec-drawer-w',width+'px');handle.setAttribute('aria-valuenow',String(width));if(persist)try{localStorage.setItem(key,String(width));}catch{}};
    try{const saved=Number(localStorage.getItem(key));if(saved>0 && Number.isFinite(saved))width=saved;}catch{}
    apply(width);
    handle.onpointerdown=e=>{if(e.button!==0)return;pointer=e.pointerId;startX=e.clientX;startWidth=clip.getBoundingClientRect().width;handle.setPointerCapture(e.pointerId);e.preventDefault();};
    handle.onpointermove=e=>{if(pointer===e.pointerId)apply(startWidth+startX-e.clientX);};
    handle.onpointerup=e=>{if(pointer!==e.pointerId)return;apply(width,true);pointer=null;handle.releasePointerCapture(e.pointerId);};
    handle.onpointercancel=()=>{pointer=null;};handle.ondblclick=()=>apply(780,true);
    handle.onkeydown=e=>{if(e.key==='ArrowLeft' || e.key==='ArrowRight'){e.preventDefault();apply(width+(e.key==='ArrowLeft'?20:-20),true);}if(e.key==='Home')apply(780,true);};
    window.addEventListener('resize',()=>apply(width));clip.append(handle);
  }
  ensureAdd():void{
    let add=document.getElementById('tkadd');
    if(!add){add=button('',()=>{},'tk-handle tk-add');add.id='tkadd';add.append(icon('plus'));this.handles.append(add);}
    add.title=tr("js.extchat.add");add.setAttribute('aria-label',tr("js.extchat.add"));add.setAttribute('aria-haspopup','menu');
  }
  geometry():void{
    const header=document.querySelector('.dwrap > .top'),height=win.WsExtChatHost?.height() ?? window.innerHeight-(header?.getBoundingClientRect().bottom || 0);
    this.sheet.style.setProperty('--tkh',Math.max(0,height)+'px');
    this.sheet.style.setProperty('--tktop',Math.max(0,header?.getBoundingClientRect().bottom || 0)+'px');
  }
  async reload():Promise<void>{
    try{
      const r=await this.api.call<{drawers:Drawer[];available_plugins:Plugin[]}>('/drawers');this.drawers=r.drawers || [];this.plugins=r.available_plugins || [];this.renderHandles();this.ensureAdd();
      if(this.active){const drawer=this.drawers.find(d=>d.drawer_id===this.active!.drawer_id);if(!drawer){this.close();return;}this.active=drawer;}
    }catch(e){report(e,this.error);}
  }
  renderHandles():void{
    this.keyed.update(this.drawers.filter(d=>!d.hidden),d=>d.drawer_id,d=>{
      const b=button('',()=>{if(this.active?.drawer_id===d.drawer_id)this.close();else void this.open(d.drawer_id);},'tk-handle ec-handle'+(this.active?.drawer_id===d.drawer_id?' open':''));
      b.dataset.extChatDrawer=d.drawer_id;b.setAttribute('aria-expanded',String(this.active?.drawer_id===d.drawer_id));b.setAttribute('aria-controls','ecdrawer');b.style.setProperty('--ec-accent',drawerAccent(d.accent));
      b.append(icon(d.domain==='mail'?'mail':'messages-square'),el('span','hl',d.label || this.plugins.find(p=>p.plugin_id===d.plugin_id)?.name || d.plugin_id));
      const dot=el('span','ec-dot'+((['stopped','error','rate_limited'].includes(d.plugin_status) || d.auth_state==='reauth_required')?' off':''));dot.title=tr(statusKeys[['stopped','error','rate_limited','starting'].includes(d.plugin_status)?d.plugin_status:d.auth_state] || statusKeys[d.plugin_status] || "js.extchat.online");b.append(dot);
      if(d.unread_count || d.unread_mention_count)b.append(el('span','tk-badge',d.unread_mention_count?'@'+d.unread_mention_count:String(d.unread_count)));
      b.append(icon(this.active?.drawer_id===d.drawer_id?'chevron-up':'chevron-down'));return b;
    },d=>JSON.stringify([d,this.active?.drawer_id===d.drawer_id,this.plugins.find(p=>p.plugin_id===d.plugin_id)?.name]));
  }
  async open(id:string):Promise<void>{
    const drawer=this.drawers.find(d=>d.drawer_id===id);if(!drawer)return;
    if(this.active?.drawer_id!==id){if(this.active)releaseUserDirectory(this.active.plugin_id,this.workspace);this.clearViews();this.workspace=drawer.workspace_ext_id || '';this.signature='';this.tab=drawer.domain;}
    this.active=drawer;this.sheet.setAttribute('open','');this.sheet.classList.add('open');this.geometry();this.add.close();
    document.dispatchEvent(new CustomEvent('ws:drawer-open',{detail:{extChat:true}}));
    document.dispatchEvent(new CustomEvent('tk:drawer-open',{detail:{extChat:true}}));
    this.renderHandles();await this.loadRuntime();
    if(this.active?.drawer_id!==id)return;
    void this.sync();
  }
  close():void{this.generation++;if(this.active)releaseUserDirectory(this.active.plugin_id,this.workspace);this.active=null;this.sheet.removeAttribute('open');this.sheet.classList.remove('open');this.renderHandles();window.clearTimeout(this.ephemeralTimer);}
  clearViews():void{releaseDepartedUserDirectories(this.active?.plugin_id,this.workspace);for(const v of this.views.values())if(v instanceof ChatView || v instanceof MailView || v instanceof ContactsOrgView)v.dispose();this.views.clear();this.viewSlot.replaceChildren();this.ephemeral.clear();window.clearTimeout(this.ephemeralTimer);}
  async loadRuntime():Promise<void>{
    const drawer=this.active;if(!drawer)return;const gen=++this.generation;
    try{
      const r=await this.api.call<Runtime>(this.api.plugin(drawer.plugin_id)+'/workspaces');if(gen!==this.generation)return;this.runtime=r;this.caps=new Set(r.capabilities || []);
      if(!drawer.workspace_ext_id && !r.workspaces.some(w=>w.workspace_ext_id===this.workspace))this.workspace=r.workspaces[0]?.workspace_ext_id || '';
      const plugin=this.plugins.find(p=>p.plugin_id===drawer.plugin_id);
      const reason=drawer.workspace_removed || (drawer.workspace_ext_id && !r.workspaces.some(w=>w.workspace_ext_id===drawer.workspace_ext_id))?"js.extchat.workspace_removed":!plugin?.capabilities_known?"js.extchat.unknown_until_started":!this.caps.has(drawer.domain)?"js.extchat.unsupported":!r.workspaces.length?"js.extchat.no_workspaces":'';
      this.renderHeader();
      if(reason){this.clearViews();this.signature='';this.main.replaceChildren(this.empty(reason));return;}
      const sig=JSON.stringify([drawer.drawer_id,this.workspace,[...this.caps].sort(),r.limits]);if(sig!==this.signature){this.clearViews();this.signature=sig;}
      if(!tabs(this.caps).includes(this.tab))this.tab=tabs(this.caps)[0]!;
      await this.loadRooms();if(gen!==this.generation)return;this.showTab(this.tab);
    }catch(e){if(gen===this.generation){report(e,this.error);this.main.replaceChildren(this.empty("js.extchat.unavailable"));}}
  }
  empty(key:string):HTMLElement{const n=el('div','ec-empty');n.append(el('p','',tr(key)),holdButton(tr("js.extchat.remove_drawer"),()=>{void this.remove();}));return n;}
  renderHeader():void{
    const d=this.active,r=this.runtime;if(!d || !r)return;
    const title=el('strong','ec-title',d.label || d.plugin_id);this.header.replaceChildren(icon(d.domain==='mail'?'mail':'messages-square'),title);
    if(!d.workspace_ext_id && r.workspaces.length>1){
      const select=el('select');select.setAttribute('aria-label',tr("js.extchat.workspace"));
      for(const w of r.workspaces || []){const op=el('option','',w.display_name);op.value=w.workspace_ext_id;select.append(op);}select.value=this.workspace;
      select.onchange=()=>{if(this.active&&this.workspace!==select.value)releaseUserDirectory(this.active.plugin_id,this.workspace);this.workspace=select.value;this.signature='';void this.loadRuntime().then(()=>this.sync());};this.header.append(select);
    }
    const status=button(tr(statusKeys[['stopped','error','rate_limited','starting'].includes(r.status)?r.status:r.auth_state] || statusKeys[r.status] || "js.extchat.online"),()=>this.authenticate(r.active_challenge),'ec-status');
    status.disabled=!r.active_challenge;status.title=tr("js.extchat.reauth");this.header.append(status);
    const more=el('details','ec-overflow'),summary=el('summary','', '⋯'),menu=el('div','ec-menu');summary.setAttribute('aria-label',tr("js.extchat.more"));
    menu.append(button(tr("js.extchat.rename"),()=>{more.open=false;this.rename();}),button(tr("js.extchat.refresh"),()=>{more.open=false;void this.sync();}),button(tr("js.extchat.capabilities"),()=>{more.open=false;this.inspect();}),holdButton(tr("js.extchat.remove_drawer"),()=>{more.open=false;void this.remove();}));
    more.append(summary,menu);this.header.append(more,button(tr("js.extchat.close"),()=>this.close(),'ec-close'));
  }
  async loadRooms():Promise<void>{
    const d=this.active;if(!d)return;const ws=this.workspace;
    const r=await this.api.call<{conversations:Conversation[]}>(this.api.plugin(d.plugin_id)+'/conversations'+query({workspace_id:ws}));
    if(this.active?.drawer_id!==d.drawer_id || ws!==this.workspace)return;this.rooms=r.conversations || [];
    for(const v of this.views.values())if(v instanceof ChatView || v instanceof MailView)v.update(this.rooms);
  }
  showTab(tab:Tab):void{
    const d=this.active,r=this.runtime;if(!d || !r || !tabs(this.caps).includes(tab))return;this.tab=tab;
    let view=this.views.get(tab);
    if(!view){
      const ctx:RenderContext={plugin:d.plugin_id,mention:id=>profile(this.api,d.plugin_id,this.workspace,id,this.caps,ids=>{void this.openDM(ids);}),channel:id=>{this.showTab('chat');const v=this.views.get('chat');if(v instanceof ChatView)v.pick(id);},quote:id=>{void this.jump(id);},snippet:id=>unescapeText(this.currentRoom()?.rows.find(m=>m.ext_msg_id===id)?.plain_fallback || '')};
      const opts={api:this.api,plugin:d.plugin_id,workspace:this.workspace,caps:this.caps,limits:r.limits || {},ctx,selected:()=>this.renderEphemeral(),sent:()=>{void this.reload();void this.loadRooms();}};
      if(tab==='chat'){view=new ChatView(opts);view.update(this.rooms);}
      else if(tab==='mail'){view=new MailView(opts);view.update(this.rooms);}
      else if(tab==='search')view=new SearchView(this.api,d.plugin_id,this.workspace,this.caps,m=>{this.showTab(m.mail_meta?'mail':'chat');const v=this.views.get(this.tab);if(v instanceof ChatView || v instanceof MailView)v.pick(m.conversation_ext_id);void this.jump(m.ext_msg_id);});
      else view=new ContactsOrgView(this.api,d.plugin_id,this.workspace,this.caps,!this.caps.has('user_directory'),ids=>{void this.openDM(ids);});
      this.views.set(tab,view);
    }
    const nav=rail(this.caps,tab,t=>this.showTab(t));this.main.replaceChildren(nav,this.viewSlot);this.viewSlot.replaceChildren(view.host);this.currentRoom()?.settle();this.renderEphemeral();
  }
  currentRoom(){const v=this.views.get(this.tab);return v instanceof ChatView || v instanceof MailView?v.pane:null;}
  async jump(id:string):Promise<void>{
    const pane=this.currentRoom();if(!pane)return;
    for(let i=0;i<20 && !pane.rows.some(m=>m.ext_msg_id===id) && pane.hasOlder;i++)await pane.load(true);
    const node=pane.host.querySelector<HTMLElement>('[data-message="'+CSS.escape(id)+'"]');
    if(node){node.scrollIntoView({block:'center'});node.tabIndex=-1;node.focus({preventScroll:true});}else this.error.textContent=tr("js.extchat.message_not_loaded");
  }
  async openDM(ids:string[]):Promise<void>{
    const d=this.active;if(!d || !this.caps.has('open_dm'))return;
    try{const r=await this.api.call<{conversation:{conv_id:string}}>(this.api.plugin(d.plugin_id)+'/conversations/open-dm','POST',{workspace_id:this.workspace,ext_user_ids:ids});await this.loadRooms();this.showTab('chat');const v=this.views.get('chat');if(v instanceof ChatView)v.pick(r.conversation.conv_id);}catch(e){report(e,this.error);}
  }
  async sync():Promise<void>{
    const d=this.active;if(!d)return;
    try{await this.api.call(this.api.plugin(d.plugin_id)+'/sync-now','POST',{workspace_id:this.workspace});if(this.active?.drawer_id!==d.drawer_id)return;await this.reload();await this.loadRuntime();const v=this.views.get(this.tab);if(v instanceof ChatView || v instanceof MailView)v.refresh();}catch(e){report(e,this.error);}
  }
  rename():void{
    const d=this.active;if(!d)return;const dlg=el('dialog','ec-dialog'),input=el('input'),accent=accentSelect(d.accent),error=el('div','ec-error');input.value=d.label;
    dlg.append(field(tr("js.extchat.label"),input),field(tr("js.extchat.accent"),accent),error,button(tr("js.extchat.save"),()=>{void this.api.call('/drawers/'+encodeURIComponent(d.drawer_id),'PATCH',{label:input.value,accent:accent.value}).then(async()=>{await this.reload();this.renderHeader();dlg.close();}).catch(e=>report(e,error));}),button(tr("js.extchat.close"),()=>dlg.close()));dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();
  }
  async remove():Promise<void>{
    const d=this.active;if(!d)return;try{await this.api.call('/drawers/'+encodeURIComponent(d.drawer_id),'DELETE');releaseUserDirectory(d.plugin_id,this.workspace);this.close();this.clearViews();await this.reload();}catch(e){report(e,this.error);}
  }
  inspect():void{
    const dlg=el('dialog','ec-dialog'),list=el('ul');for(const cap of [...this.caps].sort())list.append(el('li','',cap));dlg.append(el('h3','',tr("js.extchat.capabilities")),list,button(tr("js.extchat.close"),()=>dlg.close()));dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();
  }
  authenticate(challenge?:Challenge):void{
    const d=this.active;if(!d || !challenge)return;const dlg=el('dialog','ec-dialog'),form=el('form'),error=el('div','ec-error'),inputs=new Map<string,HTMLInputElement>();
    form.append(el('h3','',tr("js.extchat.reauth")),el('p','',challenge.message || ''));
    if(challenge.qr_text)form.append(el('pre','',challenge.qr_text));
    if(challenge.challenge_asset_blob_id){const img=el('img','ec-image');img.alt=tr("js.extchat.reauth");img.src='/api/extensions/'+encodeURIComponent(d.plugin_id)+'/blobs/'+encodeURIComponent(challenge.challenge_asset_blob_id);form.append(img);}
    for(const schema of challenge.fields_schema || []){const input=el('input');input.type=schema.type==='password'?'password':'text';input.name=schema.key;input.required=!!schema.required;input.autocomplete='off';input.placeholder=schema.placeholder || '';inputs.set(schema.key,input);form.append(field(schema.label || schema.key,input));}
    const submit=async(action:string):Promise<void>=>{try{await this.api.call('/api/extensions/'+encodeURIComponent(d.plugin_id)+'/auth/submit','POST',{challenge_id:challenge.challenge_id,action,values:Object.fromEntries([...inputs].map(([k,v])=>[k,v.value]))});dlg.close();await this.reload();await this.loadRuntime();}catch(e){report(e,error);}};
    form.append(error,button(tr("js.extchat.submit"),()=>{if(form.reportValidity())void submit('submit');},'ec-primary'),button(tr("js.extchat.cancel"),()=>{void submit('cancel');}),button(tr("js.extchat.close"),()=>dlg.close()));form.onsubmit=e=>{e.preventDefault();void submit('submit');};dlg.append(form);dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();
  }
  connect():void{
    this.source=new EventSource('/api/ext/chat/events');
    this.source.onopen=()=>{this.needsList=this.needsRuntime=this.needsRooms=this.needsMessages=this.needsProposals=true;this.schedule();};
    for(const kind of eventNames)this.source.addEventListener(kind,e=>{
      let event:LiveEvent;try{event=JSON.parse((e as MessageEvent).data) as LiveEvent;}catch{return;}
      if(!event || typeof event.plugin_id!=='string' || !event.payload || typeof event.payload!=='object')return;
      if(kind==='ephemeral'){this.onEphemeral(event);return;}
      const work=eventWork(kind,event,this.active?{plugin:this.active.plugin_id,workspace:this.workspace,room:this.currentRoom()?.options.room.conversation_ext_id || ''}:null);
      this.needsList ||= work.list;this.needsRuntime ||= work.runtime;this.needsRooms ||= work.rooms;this.needsMessages ||= work.messages;this.needsProposals ||= work.proposals;
      this.schedule();
    });
    window.addEventListener('pagehide',()=>{this.source?.close();window.clearTimeout(this.ephemeralTimer);},{once:true});
  }
  schedule():void{if(this.queued || this.flushing)return;this.queued=true;queueMicrotask(()=>{void this.flush();});}
  async flush():Promise<void>{
    this.queued=false;this.flushing=true;
    const list=this.needsList,runtime=this.needsRuntime,rooms=this.needsRooms,messages=this.needsMessages,proposals=this.needsProposals;
    this.needsList=this.needsRuntime=this.needsRooms=this.needsMessages=this.needsProposals=false;
    try{
      if(list)await this.reload();
      if(runtime)await this.loadRuntime();else if(rooms)await this.loadRooms();
      if(messages){const v=this.views.get(this.tab);if(v instanceof ChatView || v instanceof MailView)v.refresh();}
      else if(proposals)void this.currentRoom()?.proposals();
    }catch(e){report(e,this.error);}
    finally{this.flushing=false;if(this.needsList || this.needsRuntime || this.needsRooms || this.needsMessages || this.needsProposals)this.schedule();}
  }
  onEphemeral(event:LiveEvent):void{
    const p=event.payload,kind=String(p.kind || ''),pane=this.currentRoom();
    const keys:Record<string,string>={typing:"js.extchat.typing",presence:"js.extchat.presence",read_cursor_live:"js.extchat.read_live"};
    const cap=kind==='typing'?'typing':kind==='presence'?'presence':'read_receipts';
    if(!pane || this.active?.plugin_id!==event.plugin_id || p.workspace_id!==this.workspace || (p.conv_id!==pane.options.room.conversation_ext_id && !(kind==='presence' && !p.conv_id)) || !this.caps.has(cap) || !keys[kind])return;
    const expires=Date.parse(String(p.expires_at));if(!Number.isFinite(expires) || expires<=Date.now())return;
    const room=String(p.conv_id || ''),key=[room,kind,p.ext_user_id].join(':');this.ephemeral.set(key,{text:tr(keys[kind]!,String(p.ext_user_id || '')),expires,room});this.renderEphemeral();
  }
  renderEphemeral():void{
    window.clearTimeout(this.ephemeralTimer);const now=Date.now();for(const [key,value] of this.ephemeral)if(value.expires<=now)this.ephemeral.delete(key);
    const pane=this.currentRoom();if(pane)pane.ephemeral.textContent=[...this.ephemeral.values()].filter(v=>!v.room || v.room===pane.options.room.conversation_ext_id).map(v=>v.text).join(' · ');
    if(this.ephemeral.size)this.ephemeralTimer=window.setTimeout(()=>this.renderEphemeral(),Math.max(1,Math.min(...[...this.ephemeral.values()].map(v=>v.expires))-now));
  }
}

function mount():boolean{
  const handles=document.getElementById('tkhandles');if(!handles || !document.documentElement.hasAttribute('data-sysopen'))return false;
  new DrawerClient(handles);return true;
}
if(!mount()){
  const observer=new MutationObserver(()=>{if(mount())observer.disconnect();});
  observer.observe(document.body,{childList:true,subtree:true});
  window.addEventListener('pagehide',()=>observer.disconnect(),{once:true});
}
