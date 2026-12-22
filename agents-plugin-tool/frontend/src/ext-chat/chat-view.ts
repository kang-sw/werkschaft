import { ApiError, avatar, userDirectory, blobURL, button, el, field, holdButton, icon, query, report, tr } from './api.ts';
import type { ChatAPI, Conversation, Limits, MailMeta, Message, MessagePage, SendPayload, MembersResult } from './api.ts';
import { byteCompare, preflight, roomVisible } from './capabilities.ts';
import { detailPanel } from './detail-panel.ts';
import { detailOccludes, filterRooms, groupedMessage, Generation, KeyedList, mergeMessages, messageKey, ReadCursor } from './state.ts';
import { renderBody, unescapeText } from './wsext-render.ts';
import type { RenderContext } from './wsext-render.ts';
import { ProposalTray } from './proposal-tray.ts';
import type { RoomFilter } from './state.ts';
import type { Proposal } from './api.ts';

const validationKeys: Record<string,string> = {empty:"js.extchat.empty",text_limit:"js.extchat.text_limit",count_limit:"js.extchat.count_limit",file_limit:"js.extchat.file_limit"};
export class Composer {
  readonly host=el('form','ec-composer'); readonly text=el('textarea','ec-compose-text');
  readonly error=el('div','ec-error'); readonly context=el('div','ec-compose-context');
  readonly filesInput=el('input'); readonly filesRow=el('div','ec-files'); readonly sendButton: HTMLButtonElement;
  files:File[]=[]; reply=''; broadcast=false; readonly metaInputs=new Map<string,HTMLInputElement>();
  constructor(caps:ReadonlySet<string>, limits:Limits, submit:(text:string,files:File[],meta?:MailMeta)=>Promise<void>, mail=false) {
    this.text.placeholder=tr("js.extchat.compose");this.text.rows=2;this.text.setAttribute('aria-label',tr("js.extchat.compose"));
    this.context.hidden=true;
    const counter=el('small','ec-muted'), actions=el('div','ec-compose-actions'), tools=el('div','ec-tools');
    if (mail) {
      this.host.classList.add('ec-mail-composer');
      for (const [key,label] of [['to',"js.extchat.to"],['cc',"js.extchat.cc"],['subject',"js.extchat.subject"],['bcc',"js.extchat.bcc"],['in_reply_to',"js.extchat.in_reply_to"]] as const) {
        const input=el('input');input.name=key;this.metaInputs.set(key,input);
        if(key==='in_reply_to'){input.type='hidden';this.host.append(input);}else this.host.append(field(tr(label),input));
      }
    }
    if (caps.has('attachments_out')) {
      this.filesInput.type='file';this.filesInput.multiple=true;this.filesInput.hidden=true;
      this.filesInput.onchange=()=>{this.files.push(...Array.from(this.filesInput.files || []));this.filesInput.value='';this.updateFiles();count();};
      const attach=button('',()=>this.filesInput.click());attach.title=tr("js.extchat.attach");attach.setAttribute('aria-label',attach.title);attach.append(icon('paperclip'));tools.append(attach,this.filesInput);
    }
    this.sendButton=button(tr("js.extchat.send"),()=>{void send();},'ec-primary');
    const count=():void=>{ const bytes=new TextEncoder().encode(this.text.value).length;counter.textContent=tr("js.extchat.counter",this.text.value.length,bytes,limits.max_text_bytes || '∞');const invalid=preflight(this.text.value,this.files,limits);this.sendButton.disabled=!!invalid;this.error.textContent=invalid && invalid!=='empty'?tr(validationKeys[invalid]!):''; };
    const send=async():Promise<void>=>{
      const invalid=preflight(this.text.value,this.files,limits);if(invalid){this.error.textContent=tr(validationKeys[invalid]!);return;}
      const split=(key:string):string[]=>(this.metaInputs.get(key)?.value || '').split(',').map(s=>s.trim()).filter(Boolean);
      const meta=mail?{subject:this.metaInputs.get('subject')?.value || '',to:split('to'),cc:split('cc'),bcc:split('bcc'),in_reply_to:this.metaInputs.get('in_reply_to')?.value}:undefined;
      this.sendButton.disabled=true;this.text.disabled=true;this.filesInput.disabled=true;
      for(const input of this.metaInputs.values())input.disabled=true;
      // Submission transfers a snapshot to the failed-send registry before the
      // composer is cleared. Editing a new draft cannot change an explicit retry.
      const text=this.text.value,files=[...this.files];
      try { await submit(text,files,meta); this.text.value='';this.files=[];this.updateFiles();this.reply='';this.context.hidden=true; }
      catch(e){report(e,this.error);}finally{this.text.disabled=false;this.filesInput.disabled=false;for(const input of this.metaInputs.values())input.disabled=false;count();}
    };
    if (caps.has('thread_broadcast') && !mail) { const input=el('input');input.type='checkbox';input.onchange=()=>{this.broadcast=input.checked;}; tools.append(field(tr("js.extchat.broadcast"),input)); }
    this.text.oninput=count;
    this.text.onkeydown=e=>{if(e.key==='Enter' && (e.ctrlKey || e.metaKey)){e.preventDefault();void send();}};
    this.host.onsubmit=e=>{e.preventDefault();void send();};
    actions.append(tools,counter,this.sendButton);this.host.append(this.context,this.text,this.filesRow,actions,this.error);this.host.hidden=!caps.has('send');count();
  }
  updateFiles():void { this.filesRow.replaceChildren(...this.files.map((file,i)=>button(file.name+' ×',()=>{this.files.splice(i,1);this.updateFiles();this.text.dispatchEvent(new Event('input'));},'ec-attachment'))); }
  quote(m:Message):void {this.reply=m.ext_msg_id;this.context.replaceChildren(el('span','',unescapeText(m.plain_fallback || m.text_md)),button(tr("js.extchat.close"),()=>{this.reply='';this.context.hidden=true;}));this.context.hidden=false;this.text.focus();}
  mailReply(m:Message):void {this.metaInputs.get('subject')!.value=m.mail_meta?.subject || '';this.metaInputs.get('to')!.value=m.sender_ext_id;this.metaInputs.get('in_reply_to')!.value=m.ext_msg_id;this.text.focus();}
}
export interface Attempt {payload:SendPayload;files:File[];retryAt:number;error:string}
export interface RoomOptions { api:ChatAPI; plugin:string; workspace:string; room:Conversation; caps:ReadonlySet<string>; limits:Limits; ctx:RenderContext; thread?:string; mail?:boolean; submitTo?(text:string,files:File[],meta?:MailMeta):Promise<void>; sent?(m:Message):void; selected?():void; relocate?(source:RoomPane,m:Message,attempt?:Attempt):Promise<void> }
export class RoomPane {
  readonly host=el('section','ec-pane ec-room'); readonly timeline=el('div','ec-timeline'); readonly rowsHost=el('div');
  readonly list=new KeyedList<Message | {divider:true}>(this.rowsHost); readonly composer:Composer; readonly tray:ProposalTray;
  readonly options:RoomOptions; readonly generation=new Generation(); readonly proposalGeneration=new Generation(); readonly error=el('div','ec-error'); readonly ephemeral=el('div','ec-ephemeral');
  readonly older:HTMLButtonElement; readonly cursor:ReadCursor; readonly initialCursor:number; readonly initialCursorID:string; readonly attempts=new Map<string,Attempt>();
  rows:Message[]=[]; hasOlder=false; backfillCursor=''; backfillExhausted=false; loadingOlder=false; settleTimer=0; disposed=false; threadPane:RoomPane|null=null; detailOpen=false;
  readonly title=el('strong');readonly topic=el('small','ec-muted');
  readonly threadHost=el('aside','ec-thread ec-detail'); readonly preferences=el('div','ec-room-prefs');
  constructor(options:RoomOptions) {
    this.options=options;const {room,caps,limits,api}=options;this.cursor=new ReadCursor(room.local_last_read_ts_ms,room.local_last_read_ext_msg_id);this.initialCursor=this.cursor.ts;this.initialCursorID=this.cursor.id;
    const header=el('header','ec-room-header');this.title.textContent=options.thread?tr("js.extchat.thread"):room.display_name;this.topic.textContent=room.topic;header.append(this.title,this.topic);
    if(!options.thread) {
      this.prefControls();
      if(caps.has('member_roster')) header.append(button(tr("js.extchat.members"),()=>{void this.members();}));
      header.append(this.preferences);
    }
    this.older=button(tr("js.extchat.older"),()=>{void this.load(true);});this.timeline.tabIndex=0;this.timeline.setAttribute('aria-label',tr("js.extchat.messages"));
    this.timeline.append(this.older,this.rowsHost);this.timeline.onscroll=()=>{if(this.timeline.scrollTop<8 && this.hasOlder) void this.load(true);this.settle();};
    this.composer=new Composer(caps,limits,(text,files,meta)=>options.submitTo ? options.submitTo(text,files,meta) : this.submit(text,files,meta),!!options.mail);
    if(!options.thread) { const broadcast=this.composer.host.querySelector('input[type=checkbox]')?.closest('label');if(broadcast)broadcast.remove(); }
    this.tray=new ProposalTray(api);this.host.append(header,this.error,this.timeline,this.ephemeral,this.tray.host,this.composer.host);
    void this.load();void this.proposals();
  }
  updateRoom(room:Conversation):void {
    const old=this.options.room;
    this.options.room=room;
    if(!this.options.thread && this.title.textContent!==room.display_name)this.title.textContent=room.display_name;
    if(this.topic.textContent!==room.topic)this.topic.textContent=room.topic;
    if(old.agent_read_opt_in!==room.agent_read_opt_in || old.allow_approval_mode!==room.allow_approval_mode || old.pinned_local!==room.pinned_local)this.prefControls();
    this.threadPane?.updateRoom(room);
  }
  prefControls():void {
    const {api,plugin,workspace,room,caps}=this.options;
    this.preferences.replaceChildren();
    for(const [key,label] of [['agent_read_opt_in',"js.extchat.agent_read"],['allow_approval_mode',"js.extchat.allow_approval"],...(caps.has('pin')?[['pinned_local',"js.extchat.pin"]] as const:[])] as const) {
      const k=key as 'agent_read_opt_in'|'allow_approval_mode'|'pinned_local';
      const b=button(tr(label),()=>{b.disabled=true;void api.call(api.room(plugin,room.conversation_ext_id)+'/prefs','PATCH',{workspace_id:workspace,[k]:!room[k]}).then(()=>{room[k]=!room[k];this.prefControls();}).catch(e=>report(e,this.error)).finally(()=>{b.disabled=false;});},'ec-pill');
      b.setAttribute('aria-pressed',String(room[k]));this.preferences.append(b);
    }
  }
  async proposals():Promise<void> {
    if(this.options.thread) return; const {api,plugin,workspace,room}=this.options; const gen=this.proposalGeneration.next();
    try {const result=await api.call<{proposals:Proposal[]}>('/proposals'+query({plugin_id:plugin,workspace_id:workspace,conv_id:room.conversation_ext_id}));if(!this.disposed && this.proposalGeneration.current(gen))this.tray.update(result.proposals || []);}catch(e){if(!this.disposed)report(e,this.error);}
  }
  async load(older=false):Promise<void> {
    if(this.disposed || (older && this.loadingOlder))return;const {api,plugin,workspace,room,caps,thread}=this.options;
    const gen=older?this.generation.value:this.generation.next();if(older)this.loadingOlder=true;
    const first=this.rows[0],anchor=this.rows.find(m=>m.delivery_state==='committed'),beforeHeight=older?this.timeline.scrollHeight:0;
    try {
      const page=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,limit:older?50:Math.min(200,Math.max(50,this.rows.length)),before_sort_key:older?first?.sort_key:undefined,before_ext_msg_id:older?first?.ext_msg_id:undefined}));
      if(this.disposed || !this.generation.current(gen))return;
      let messages=page.messages || [];
      if(older && !messages.length && caps.has('sync_backfill') && !this.backfillExhausted) {
        const fetched=await api.call<{next_cursor:string;fetched:number}>(api.room(plugin,room.conversation_ext_id)+'/backfill','POST',{workspace_id:workspace,cursor:this.backfillCursor,limit:50,direction:'older'});this.backfillCursor=fetched.next_cursor || '';this.backfillExhausted=!this.backfillCursor;
        if(this.disposed || !this.generation.current(gen))return;
        const back=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,before_sort_key:first?.sort_key,before_ext_msg_id:first?.ext_msg_id}));messages=back.messages || [];page.has_more_older=back.has_more_older || !!this.backfillCursor;
      }
      // Revalidate every loaded page on reconnect or invalidation. Keeping an
      // old page unchanged would preserve deleted or edited rows beyond the
      // HTTP page limit even though the latest window was authoritative.
      if(!older && anchor){
        const compare=(a:Message,b:Message):number=>byteCompare(a.sort_key,b.sort_key) || byteCompare(a.ext_msg_id,b.ext_msg_id);
        while(page.has_more_older && messages[0] && compare(messages[0],anchor)>0){
          const before=messages[0];
          const previous=await api.call<MessagePage>(api.room(plugin,room.conversation_ext_id)+'/messages'+query({workspace_id:workspace,thread_root_id:thread,limit:200,before_sort_key:before.sort_key,before_ext_msg_id:before.ext_msg_id}));
          if(this.disposed || !this.generation.current(gen))return;
          const rows=previous.messages || [];
          if(!rows.length || compare(rows[0]!,before)>=0)break;
          messages=[...rows,...messages];page.has_more_older=previous.has_more_older;
        }
        const within=messages.filter(m=>compare(m,anchor)>=0);
        page.has_more_older ||= within.length<messages.length;messages=within;
      }
      const retained=older?this.rows:this.rows.filter(m=>m.delivery_state!=='committed' && this.attempts.has(m.client_msg_id));
      this.rows=mergeMessages(retained,messages);
      this.hasOlder=page.has_more_older || (caps.has('sync_backfill') && !this.backfillExhausted);this.older.hidden=!this.hasOlder;
      const firstLoad=!this.list.nodes.size;this.render();
      if(older)this.timeline.scrollTop+=this.timeline.scrollHeight-beforeHeight;else if(firstLoad)this.timeline.scrollTop=this.timeline.scrollHeight;
      this.settle();
    }catch(e){if(!this.disposed)report(e,this.error);}finally{if(older)this.loadingOlder=false;}
  }
  render():void {
    let divided=false;const rows:(Message|{divider:true})[]=[];
    for(const row of this.rows){if(!divided && (row.ts_ms>this.initialCursor || (row.ts_ms===this.initialCursor && byteCompare(row.ext_msg_id,this.initialCursorID)>0)) && row.delivery_state==='committed'){if(this.initialCursor>0)rows.push({divider:true});divided=true;}rows.push(row);}
    const groups=new Map(this.rows.map((m,i)=>[messageKey(m),groupedMessage(this.rows[i-1],m)]));
    this.list.update(rows,m=>'divider' in m?'new':messageKey(m),m=>'divider' in m?el('div','ec-new',tr("js.extchat.new_messages")):this.message(m,groups.get(messageKey(m))),m=>JSON.stringify([m,'divider' in m?false:groups.get(messageKey(m)),'divider' in m?'':userDirectory(this.options.plugin,this.options.workspace).get(m.sender_ext_id)]));
  }
  message(m:Message,grouped=false):HTMLElement {
    const {caps,ctx,limits}=this.options, row=el('article','ec-message');row.dataset.message=m.ext_msg_id;
    const name=m.sender_display_name || userDirectory(this.options.plugin,this.options.workspace).get(m.sender_ext_id)?.display_name || m.sender_ext_id;
    if(grouped)row.classList.add('ec-msg-grouped');if(m.sender_is_self)row.classList.add('ec-msg-self');
    if(!grouped)row.append(avatar(ctx.plugin,name || tr("js.extchat.you"),m.sender_avatar_blob_id));
    const head=el('div','ec-message-head'),sender=m.sender_ext_id?button(name,()=>ctx.mention(m.sender_ext_id),'ec-sender'):el('span','ec-sender',tr("js.extchat.you"));if(!grouped)head.append(sender);head.append(el('time','ec-muted',new Date(m.ts_ms).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})));row.append(head);
    if(m.deleted_at_ms){row.append(el('p','ec-muted',tr("js.extchat.deleted")));return row;}
    if(m.reply_to_ext_msg_id)row.append(button([m.reply_preview?.sender_name,m.reply_preview?.snippet || tr("js.extchat.quote")].filter(Boolean).join(' · '),()=>ctx.quote(m.reply_to_ext_msg_id),'ec-quote'));
    row.append(renderBody(m.text_md,m.ext_tags_json,ctx));
    for(const a of m.attachments || []){const link=el('a','ec-attachment',a.filename);link.href=blobURL(ctx.plugin,a.ext_ref || 'blob:'+a.blob_id,'full',true);link.download=a.filename;row.append(link);}
    const acts=el('div',m.delivery_state==='committed'?'ec-message-actions':'ec-delivery-actions'),meta=el('div','ec-message-meta');
    const action=(b:HTMLButtonElement,name:string):HTMLButtonElement=>{const label=b.textContent || '';b.title=label;b.setAttribute('aria-label',label);b.replaceChildren(icon(name));return b;};
    if(m.delivery_state==='committed'){
      if(caps.has('threads') && !this.options.thread)acts.append(action(button(tr("js.extchat.thread"),()=>this.openThread(m.ext_msg_id)),'messages-square'));
      if(caps.has('quoted_replies'))acts.append(action(button(tr("js.extchat.quote"),()=>this.composer.quote(m)),'reply'));
      if(caps.has('edit'))acts.append(action(button(tr("js.extchat.edit"),()=>this.edit(m)),'edit'));
      if(caps.has('delete'))acts.append(action(holdButton(tr("js.extchat.delete"),()=>{void this.mutate(m,'','DELETE').catch(e=>report(e,this.error));}),'trash'));
      if(caps.has('reactions')){
        for(const r of m.reactions || [])meta.append(button(r.emoji+' '+r.count,()=>{void this.mutate(m,'/reactions','POST',{emoji:r.emoji,action:'toggle'}).catch(e=>report(e,this.error));},r.reacted_by_self?'ec-pill active':'ec-pill'));
        const react=el('select');react.setAttribute('aria-label',tr("js.extchat.react"));react.append(el('option','',tr("js.extchat.react")));
        for(const emoji of limits.supported_reactions?.length?limits.supported_reactions:['👍','❤️','✅']){const op=el('option','',emoji);op.value=emoji;react.append(op);}
        react.onchange=()=>{if(react.selectedIndex>0)void this.mutate(m,'/reactions','POST',{emoji:react.value,action:'toggle'}).catch(e=>report(e,this.error));};acts.append(react);
      }
      if(caps.has('read_receipts') && m.read_receipt)meta.append(el('small','ec-muted',tr("js.extchat.read_count",m.read_receipt.read_count)));
    }else{
      acts.append(el('small','ec-error',m.delivery_error || tr("js.extchat.sending")));
      const attempt=this.attempts.get(m.client_msg_id);
      if(m.delivery_state==='failed' && attempt){
        const retry=button(tr("js.extchat.retry"),()=>{void this.sendAttempt(attempt);},'ec-retry');const wait=attempt.retryAt-Date.now();retry.disabled=wait>0;
        if(wait>0)window.setTimeout(()=>{if(retry.isConnected)retry.disabled=false;},wait);acts.append(retry);
      }
    }
    if(meta.childElementCount)row.append(meta);if(acts.childElementCount)row.append(acts);return row;
  }
  async mutate(m:Message,suffix:string,method:string,body?:Record<string,unknown>):Promise<void>{
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/messages/'+encodeURIComponent(m.ext_msg_id)+suffix+(method==='DELETE'?query({workspace_id:workspace}):''),method,method==='DELETE'?undefined:{workspace_id:workspace,...body});await this.load();}catch(e){report(e,this.error);throw e;}
  }
  edit(m:Message):void {
    const dlg=el('dialog','ec-dialog'),input=el('textarea');input.value=unescapeText(m.text_md);input.setAttribute('aria-label',tr("js.extchat.edit"));
    dlg.append(input,button(tr("js.extchat.save"),()=>{void this.mutate(m,'','PATCH',{text_md:input.value}).then(()=>dlg.close()).catch(e=>report(e,this.error));}),button(tr("js.extchat.close"),()=>dlg.close()));dlg.onclose=()=>dlg.remove();document.body.append(dlg);dlg.showModal();
  }
  async members():Promise<void>{
    const {api,plugin,workspace,room,ctx}=this.options,parent=this.host.parentElement;if(!parent)return;this.detailOpen=true;const panel=detailPanel(parent,tr("js.extchat.members"),()=>{this.detailOpen=false;this.settle();}),body=panel.body,error=el('div','ec-error');let cursor='';
    const more=button(tr("js.extchat.more"),()=>{void load();});
    const load=async():Promise<void>=>{try{const r=await api.call<MembersResult>(api.room(plugin,room.conversation_ext_id)+'/members'+query({workspace_id:workspace,cursor}));const users=userDirectory(plugin,workspace);for(const u of r.users || [])users.set(u.ext_user_id,u);for(const m of r.members || []){const u=users.get(m.ext_user_id),row=el('div','ec-person');row.append(button(u?.display_name || m.ext_user_id,()=>ctx.mention(m.ext_user_id)),el('small','ec-muted',[u?.department,u?.title,m.role].filter(Boolean).join(' / ')));body.append(row);}this.render();cursor=r.next_cursor || '';more.hidden=!cursor;}catch(e){report(e,error);}};
    body.append(error,more);await load();
  }
  openThread(id:string):void {
    this.threadPane?.dispose();this.threadPane=new RoomPane({...this.options,thread:id});
    const parent=this.host.parentElement;if(!parent)return;
    const panel=detailPanel(parent,tr("js.extchat.thread"),()=>{this.threadPane?.dispose();this.threadPane=null;this.detailOpen=false;this.settle();},this.threadHost);
    this.detailOpen=true;
    panel.body.append(this.threadPane.host);
  }
  async submit(text:string,files:File[],meta?:MailMeta):Promise<void>{
    const {workspace,room,thread}=this.options;
    const payload:SendPayload={workspace_id:workspace,conversation_ext_id:room.conversation_ext_id,client_msg_id:'cmsg_'+crypto.randomUUID(),text_md:text};
    if(thread){payload.thread_root_id=thread;if(this.options.caps.has('thread_broadcast'))payload.thread_broadcast=this.composer.broadcast;}
    if(this.composer.reply)payload.reply_to_ext_msg_id=this.composer.reply;if(meta)payload.mail_meta=meta;
    const attempt={payload,files:[...files],retryAt:0,error:''};this.attempts.set(payload.client_msg_id,attempt);await this.sendAttempt(attempt);
  }
  async sendAttempt(attempt:Attempt):Promise<void>{
    if(attempt.retryAt>Date.now())return;const {api,plugin,workspace}=this.options,p=attempt.payload;
    const now=Date.now(),pending:Message={plugin_id:plugin,workspace_ext_id:workspace,conversation_ext_id:p.conversation_ext_id,client_msg_id:p.client_msg_id,ext_msg_id:'pending:'+p.client_msg_id,delivery_state:'sending',delivery_error:'',ts_ms:now,sort_key:String(now).padStart(20,'0')+':00000000000000000000',sender_ext_id:'',text_md:p.text_md,plain_fallback:p.text_md,ext_tags_json:'',thread_root_id:p.thread_root_id || '',thread_broadcast:!!p.thread_broadcast,reply_to_ext_msg_id:p.reply_to_ext_msg_id || '',mail_meta:p.mail_meta,deleted_at_ms:0};
    this.rows=mergeMessages(this.rows,[pending]);this.render();
    let delivered:Message|undefined;
    try{const result=await api.send(plugin,p,attempt.files);delivered=result.message;this.rows=mergeMessages(this.rows,[delivered]);this.attempts.delete(p.client_msg_id);}
    catch(e){
      if(e instanceof ApiError){attempt.retryAt=Date.now()+Math.max(0,Number(e.detail.retry_after_ms) || 0);if(typeof e.detail.conversation_ext_id==='string')p.conversation_ext_id=e.detail.conversation_ext_id;}
      attempt.error=e instanceof Error?e.message:String(e);pending.conversation_ext_id=p.conversation_ext_id;pending.delivery_state='failed';pending.delivery_error=attempt.error;this.rows=mergeMessages(this.rows,[pending]);
    }
    this.render();
    // Resolving a folder is separate from delivery: a refresh failure must never
    // turn an authoritative successful send back into a retryable send.
    try{await this.options.relocate?.(this,delivered || pending,delivered?undefined:attempt);}catch(e){report(e,this.error);}
    if(delivered)this.options.sent?.(delivered);
    this.settle();
  }
  settle():void{
    window.clearTimeout(this.settleTimer);this.settleTimer=window.setTimeout(()=>{void this.markVisible();},120);
  }
  detailOccluded():boolean { return detailOccludes(this.host.closest<HTMLElement>('[data-detail-mode]')?.dataset.detailMode,this.detailOpen); }
  async markVisible():Promise<void>{
    if(this.disposed || this.options.thread || document.hidden || !this.host.isConnected || !this.host.closest('[open]') || this.detailOccluded())return;
    const viewport=this.timeline.getBoundingClientRect();let latest:Message|undefined;
    for(const m of this.rows){const node=this.list.nodes.get(messageKey(m))?.node;if(!node)continue;const box=node.getBoundingClientRect();if(box.bottom>viewport.top && box.bottom<=viewport.bottom+1 && m.delivery_state==='committed')latest=m;}
    if(!latest)return;const candidate=new ReadCursor(this.cursor.ts,this.cursor.id);if(!candidate.advance(latest))return;
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/mark-read','POST',{workspace_id:workspace,up_to_ext_msg_id:latest.ext_msg_id,up_to_ts_ms:latest.ts_ms});this.cursor.advance(latest);}catch(e){report(e,this.error);}
  }
  dispose():void{this.disposed=true;this.detailOpen=false;this.generation.next();this.proposalGeneration.next();window.clearTimeout(this.settleTimer);this.threadPane?.dispose();this.threadHost.remove();}
}
export class ChatView {
  readonly host=el('div','ec-content'); readonly sidebar=el('aside','ec-pane ec-sidebar');readonly content=el('div','ec-room-slot');readonly roomRows=el('div','ec-room-rows');readonly list=new KeyedList<Conversation>(this.roomRows);readonly empty=el('p','ec-empty');readonly filters=el('div','ec-room-filters');readonly search=el('input','ec-room-search');filter:RoomFilter='all';searchText='';
  readonly panes=new Map<string,RoomPane>();readonly options:Omit<RoomOptions,'room'>;pane:RoomPane|null=null;selected='';rooms:Conversation[]=[];
  constructor(options:Omit<RoomOptions,'room'>){
    this.options=options;
    const localized=(value:string,fallback:string):string=>value.startsWith('js.extchat.')?fallback:value;
    const labels:{id:RoomFilter;label:string}[]=[{id:'all',label:localized(tr("js.extchat.filter_all"),"All")},{id:'unread',label:localized(tr("js.extchat.filter_unread"),"Unread")},{id:'dm',label:localized(tr("js.extchat.filter_dm"),"DM")},{id:'channel',label:localized(tr("js.extchat.filter_channels"),"Channels")}];
    for(const {id,label} of labels){const b=button(label,()=>{this.filter=id;this.update(this.rooms);},'ec-filter');b.dataset.filter=id;this.filters.append(b);}
    this.search.type='search';this.search.placeholder=tr("js.extchat.search");this.search.setAttribute('aria-label',tr("js.extchat.search"));
    this.search.oninput=()=>{this.searchText=this.search.value;this.update(this.rooms);};
    this.empty.textContent=tr("js.extchat.no_results");this.empty.hidden=true;this.sidebar.append(this.search,this.filters,this.empty,this.roomRows);this.host.append(this.sidebar,this.content);
  }
  update(rooms:Conversation[]):void{
    this.rooms=rooms.filter(c=>roomVisible(c,this.options.caps,false));
    for(const [id,pane] of this.panes){
      const room=this.rooms.find(c=>c.conversation_ext_id===id);
      if(room)pane.updateRoom(room);else{pane.dispose();this.panes.delete(id);}
    }
    const visible=filterRooms(this.rooms,this.filter || 'all',this.searchText);
    this.empty.hidden=visible.length>0;
    for(const b of this.filters.querySelectorAll('button'))b.setAttribute('aria-pressed',String(b.dataset.filter===this.filter));
    this.list.update(visible,c=>c.conversation_ext_id,c=>{const b=button('',()=>this.pick(c.conversation_ext_id),'ec-room-link'+(this.selected===c.conversation_ext_id?' active':''));
      b.append(c.kind==='dm'?avatar(this.options.plugin,c.display_name):icon(c.kind.startsWith('channel_')?'network':'users'));
      const text=el('span','ec-room-text'),top=el('span','ec-room-line'),bottom=el('span','ec-room-line');
      top.append(el('strong','',(c.kind.startsWith('channel_')?'# ':'')+c.display_name));
      if(c.pinned_local || c.is_muted)top.append(el('small','ec-muted',c.pinned_local?'◆':'◇'));
      const ts=c.last_activity_ts_ms || c.last_message_ts_ms;if(ts)top.append(el('time','ec-muted',new Date(ts).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})));
      const preview=c.last_message_preview?(c.kind!=='dm' && c.last_message_sender_name?c.last_message_sender_name+': ':'')+c.last_message_preview:c.topic;
      if(preview)bottom.append(el('small','ec-room-preview',preview));
      if(c.unread_count)bottom.append(el('span','ec-unread'+(c.unread_mention_count?' mention':''),String(c.unread_count)));
      text.append(top);if(bottom.childElementCount)text.append(bottom);b.append(text);return b;},c=>JSON.stringify([c,this.selected===c.conversation_ext_id]));
    if(!this.rooms.length){this.selected='';this.pane=null;this.content.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));}
    else if(!this.rooms.some(c=>c.conversation_ext_id===this.selected))this.pick(filterRooms(this.rooms,'all')[0]!.conversation_ext_id);
  }
  pick(id:string):void{
    if(id===this.selected && (this.pane || !id))return;this.pane?.threadHost.remove();this.selected=id;const room=this.rooms.find(c=>c.conversation_ext_id===id);
    this.content.replaceChildren();
    if(room){const cached=this.panes.get(id);this.pane=cached || new RoomPane({...this.options,room});this.panes.set(id,this.pane);this.content.append(this.pane.host);if(cached){void cached.load();void cached.proposals();}if(this.pane.threadPane)this.content.append(this.pane.threadHost);void this.options.api.call(this.options.api.plugin(this.options.plugin)+'/sync-now','POST',{workspace_id:this.options.workspace,conversation_ext_id:id}).catch(e=>report(e,this.pane!.error));}else{this.pane=null;this.content.append(el('p','ec-empty',tr("js.extchat.no_rooms")));}
    this.update(this.rooms);this.options.selected?.();
  }
  refresh():void{void this.pane?.load();void this.pane?.proposals();void this.pane?.threadPane?.load();}
  dispose():void{for(const pane of this.panes.values())pane.dispose();}
}
