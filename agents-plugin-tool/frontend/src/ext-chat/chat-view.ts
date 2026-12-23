import { ApiError, avatar, userDirectory, blobURL, button, el, field, holdButton, icon, query, report, tr } from './api.ts';
import type { ChatAPI, Conversation, Limits, MailMeta, Message, MessagePage, SendPayload, MembersResult } from './api.ts';
import { byteCompare, preflight, roomVisible } from './capabilities.ts';
import { coveringDetailOpen, detailPanel, ScrollMemory } from './detail-panel.ts';
import { detailOccludes, filterRooms, groupedMessage, Generation, KeyedList, localDayKey, mergeMessages, messageKey, ReadCursor } from './state.ts';
import { renderBody, unescapeText } from './wsext-render.ts';
import type { RenderContext } from './wsext-render.ts';
import { ProposalTray } from './proposal-tray.ts';
import { DATE_ONLY_OPTIONS } from '../conv-date-separator.ts';
import type { RoomFilter } from './state.ts';
import type { Proposal } from './api.ts';

const validationKeys: Record<string,string> = {empty:"js.extchat.empty",text_limit:"js.extchat.text_limit",count_limit:"js.extchat.count_limit",file_limit:"js.extchat.file_limit"};
// Exact values handed to submit() by one in-flight send, kept on the
// originating composer. A routed send (mail composed in Inbox, delivered
// through Sent) records its attempt on another pane, so the origin is the
// only place that still knows which visible fields it submitted.
export interface SubmittedValues { text:string; files:File[]; reply:string; meta:Record<string,string> }
export class Composer {
  readonly host=el('form','ec-composer'); readonly text=el('textarea','ec-compose-text');
  readonly error=el('div','ec-error'); readonly context=el('div','ec-compose-context');
  readonly filesInput=el('input'); readonly filesRow=el('div','ec-files'); readonly sendButton: HTMLButtonElement;
  files:File[]=[]; reply=''; broadcast=false; settled:()=>void=()=>{}; readonly metaInputs=new Map<string,HTMLInputElement>();
  pendingSubmit:SubmittedValues|null=null;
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
      const text=this.text.value,files=[...this.files],reply=this.reply,fields=[...this.metaInputs.values()].map(input=>[input,input.value] as const);
      const pending:SubmittedValues={text,files:[...files],reply,meta:Object.fromEntries(fields.map(([input,value])=>[input.name,value]))};
      this.pendingSubmit=pending;
      try {
        await submit(text,files,meta);this.text.value='';this.files=[];this.updateFiles();
        // Quote and Reply stay clickable while sending. Keep what they started.
        if(this.reply===reply){this.reply='';this.context.hidden=true;}
        for(const [input,value] of fields)if(input.value===value)input.value='';
      }
      catch(e){report(e,this.error);}finally{if(this.pendingSubmit===pending)this.pendingSubmit=null;this.text.disabled=false;this.filesInput.disabled=false;for(const input of this.metaInputs.values())input.disabled=false;count();this.settled();}
    };
    if (caps.has('thread_broadcast') && !mail) { const input=el('input');input.type='checkbox';input.onchange=()=>{this.broadcast=input.checked;}; tools.append(field(tr("js.extchat.broadcast"),input)); }
    this.text.oninput=count;
    this.text.onkeydown=e=>{if(e.key==='Enter' && (e.ctrlKey || e.metaKey)){e.preventDefault();void send();}};
    this.host.onsubmit=e=>{e.preventDefault();void send();};
    actions.append(tools,counter,this.sendButton);this.host.append(this.context,this.text,this.filesRow,actions,this.error);this.host.hidden=!caps.has('send');count();
  }
  // in_reply_to has no visible control, so it cannot hold a draft open by itself.
  hasUnsavedDraft():boolean { return !!this.text.value.trim() || this.files.length>0 || !!this.reply || [...this.metaInputs].some(([key,input])=>key!=='in_reply_to' && !!input.value.trim()); }
  updateFiles():void { this.filesRow.replaceChildren(...this.files.map((file,i)=>button(file.name+' ×',()=>{this.files.splice(i,1);this.updateFiles();this.text.dispatchEvent(new Event('input'));},'ec-attachment'))); }
  quote(m:Message):void {this.reply=m.ext_msg_id;this.context.replaceChildren(el('span','',unescapeText(m.plain_fallback || m.text_md)),button(tr("js.extchat.close"),()=>{this.reply='';this.context.hidden=true;}));this.context.hidden=false;this.text.focus();}
  mailReply(m:Message):void {this.metaInputs.get('subject')!.value=m.mail_meta?.subject || '';this.metaInputs.get('to')!.value=m.sender_ext_id;this.metaInputs.get('in_reply_to')!.value=m.ext_msg_id;this.text.focus();}
  // Same-document remount only: reinstall a captured draft verbatim. The
  // quoted-reply label is carried separately because the quoted message may
  // not be loaded yet; focus is never taken.
  restoreDraft(text:string,files:File[],reply:string,replyText:string,broadcast:boolean,meta:Readonly<Record<string,string>>):void {
    this.text.value=text;this.files=[...files];this.reply=reply;this.broadcast=broadcast;
    for(const [key,input] of this.metaInputs)input.value=meta[key] ?? '';
    this.updateFiles();
    if(reply){this.context.replaceChildren(el('span','',replyText),button(tr("js.extchat.close"),()=>{this.reply='';this.context.hidden=true;}));this.context.hidden=false;}
    else{this.context.hidden=true;this.context.replaceChildren();}
    const box=this.host.querySelector('input[type=checkbox]') as HTMLInputElement|null;if(box)box.checked=broadcast;
    this.text.dispatchEvent(new Event('input'));
  }
}
// One formatter per UI language; building one per row is measurably slow.
let dayFormat:{lang:string|undefined;format:Intl.DateTimeFormat}|undefined;
function dayLabel(ms:number):string {
  const lang=(window as unknown as {wsI18n?:{lang?:string}}).wsI18n?.lang || undefined;
  if(!dayFormat || dayFormat.lang!==lang)dayFormat={lang,format:new Intl.DateTimeFormat(lang,DATE_ONLY_OPTIONS)};
  return dayFormat.format.format(ms);
}
// A date separator is anchored to the message it precedes, so a day that
// recurs in non-monotonic display order still gets a unique key.
type TimelineRow = Message | {divider:true} | {dateMs:number;before:string};
// Message ids are arbitrary adapter strings, so every row kind has its own key
// prefix: no id can name a separator or the unread divider.
const messageRowKey=(m:Message):string=>'msg:'+messageKey(m);
const timelineKey=(row:TimelineRow):string=>'divider' in row?'unread':'dateMs' in row?'date:'+row.before:messageRowKey(row);
export interface Attempt {payload:SendPayload;files:File[];retryAt:number;error:string}
export interface RoomOptions { api:ChatAPI; plugin:string; workspace:string; room:Conversation; caps:ReadonlySet<string>; limits:Limits; ctx:RenderContext; thread?:string; mail?:boolean; submitTo?(text:string,files:File[],meta?:MailMeta):Promise<void>; sent?(m:Message):void; selected?():void; settled?():void; relocate?(source:RoomPane,m:Message,attempt?:Attempt):Promise<void> }
export class RoomPane {
  readonly host=el('section','ec-pane ec-room'); readonly timeline=el('div','ec-timeline'); readonly rowsHost=el('div');
  readonly list=new KeyedList<TimelineRow>(this.rowsHost); readonly composer:Composer; readonly tray:ProposalTray;
  readonly options:RoomOptions; readonly generation=new Generation(); readonly proposalGeneration=new Generation(); readonly error=el('div','ec-error'); readonly ephemeral=el('div','ec-ephemeral');
  readonly older:HTMLButtonElement; readonly cursor:ReadCursor; readonly initialCursor:number; readonly initialCursorID:string; readonly attempts=new Map<string,Attempt>();
  rows:Message[]=[]; hasOlder=false; backfillCursor=''; backfillExhausted=false; loadingOlder=false; settleTimer=0; disposed=false; threadPane:RoomPane|null=null;
  readonly title=el('strong');readonly topic=el('small','ec-muted');
  readonly threadHost=el('aside','ec-thread ec-detail'); readonly preferences=el('div','ec-room-prefs'); readonly header=el('header','ec-room-header');
  // Closed threads that still hold a draft or an undelivered send, by root id.
  readonly threads=new Map<string,RoomPane>(); readonly scroll=new ScrollMemory(); readonly retries=new Map<string,HTMLButtonElement>();
  // Scroll tops from a remount snapshot, applied once the first load renders
  // (the element is too short before that for a scroll offset to stick).
  pendingScroll:number[]|null=null;
  // Last timeline offset seen while attached. Detaching (the detail panel
  // closes before closeThread runs) can lose the element's own offset, so
  // shedHistory falls back to this scalar; snapshot reads pendingScroll.
  scrollTopSaved=0;
  suspended=false; renderPending=false; retryTimer=0;
  constructor(options:RoomOptions,active=true) {
    this.suspended=!active;this.options=options;const {room,caps,limits,api}=options;this.cursor=new ReadCursor(room.local_last_read_ts_ms,room.local_last_read_ext_msg_id);this.initialCursor=this.cursor.ts;this.initialCursorID=this.cursor.id;
    const header=this.header;this.title.textContent=options.thread?tr("js.extchat.thread"):room.display_name;this.topic.textContent=room.topic;header.append(this.title,this.topic);
    if(!options.thread) {
      this.prefControls();
      if(caps.has('member_roster')) header.append(button(tr("js.extchat.members"),()=>{void this.members();}));
      header.append(this.preferences);
    }
    this.older=button(tr("js.extchat.older"),()=>{void this.load(true);});this.timeline.tabIndex=0;this.timeline.setAttribute('aria-label',tr("js.extchat.messages"));
    this.timeline.append(this.older,this.rowsHost);this.timeline.onscroll=()=>{this.scrollTopSaved=this.timeline.scrollTop;if(this.timeline.scrollTop<8 && this.hasOlder) void this.load(true);this.settle();};
    this.composer=new Composer(caps,limits,(text,files,meta)=>options.submitTo ? options.submitTo(text,files,meta) : this.submit(text,files,meta),!!options.mail);
    this.composer.settled=()=>this.options.settled?.();
    if(!options.thread) { const broadcast=this.composer.host.querySelector('input[type=checkbox]')?.closest('label');if(broadcast)broadcast.remove(); }
    this.tray=new ProposalTray(api);this.host.append(header,this.error,this.timeline,this.ephemeral,this.tray.host,this.composer.host);
    if(active){void this.load();void this.proposals();}
  }
  *retainedPanes():Generator<RoomPane> { yield this;if(this.threadPane)yield this.threadPane;yield* this.threads.values(); }
  hasUnsavedDrafts():boolean { for(const pane of this.retainedPanes())if(pane.attempts.size || pane.composer.hasUnsavedDraft())return true;return false; }
  scrollers():HTMLElement[] { return [this.timeline]; }
  // Suspension drops in-flight projections. Resuming revalidates, so nothing
  // that arrived meanwhile has to be replayed. Drafts and sends are untouched.
  setActive(active:boolean):void {
    if(this.disposed || !!this.suspended===!active)return;
    if(!active){
      this.suspended=true;window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
      this.generation.next();this.proposalGeneration.next();
      if(this.timeline.isConnected)this.scrollTopSaved=this.timeline.scrollTop;
      this.scroll.capture(this.scrollers());this.threadPane?.setActive(false);return;
    }
    this.suspended=false;if(this.renderPending)this.render();else this.armRetries();
    this.scroll.restore();void this.load();void this.proposals();this.threadPane?.setActive(true);this.settle();
  }
  updateRoom(room:Conversation):void {
    const old=this.options.room;
    this.options.room=room;
    if(!this.options.thread && this.title.textContent!==room.display_name)this.title.textContent=room.display_name;
    if(this.topic.textContent!==room.topic)this.topic.textContent=room.topic;
    if(old.agent_read_opt_in!==room.agent_read_opt_in || old.allow_approval_mode!==room.allow_approval_mode || old.pinned_local!==room.pinned_local)this.prefControls();
    this.threadPane?.updateRoom(room);for(const thread of this.threads.values())thread.updateRoom(room);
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
    if(this.options.thread || this.disposed || this.suspended) return; const {api,plugin,workspace,room}=this.options; const gen=this.proposalGeneration.next();
    try {const result=await api.call<{proposals:Proposal[]}>('/proposals'+query({plugin_id:plugin,workspace_id:workspace,conv_id:room.conversation_ext_id}));if(!this.disposed && this.proposalGeneration.current(gen))this.tray.update(result.proposals || []);}catch(e){if(!this.disposed && this.proposalGeneration.current(gen))report(e,this.error);}
  }
  async load(older=false):Promise<void> {
    if(this.disposed || this.suspended || (older && this.loadingOlder))return;const {api,plugin,workspace,room,caps,thread}=this.options;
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
      // An echo proves delivery even when the send response itself was lost.
      let settled=false;for(const m of messages)if(m.delivery_state==='committed' && m.client_msg_id && this.attempts.delete(m.client_msg_id))settled=true;
      const retained=older?this.rows:this.rows.filter(m=>m.delivery_state!=='committed' && this.attempts.has(m.client_msg_id));
      this.rows=mergeMessages(retained,messages);
      this.hasOlder=page.has_more_older || (caps.has('sync_backfill') && !this.backfillExhausted);this.older.hidden=!this.hasOlder;
      const firstLoad=!this.list.nodes.size;this.render();
      if(older)this.timeline.scrollTop+=this.timeline.scrollHeight-beforeHeight;
      else if(this.pendingScroll){const tops=this.pendingScroll;this.pendingScroll=null;const hosts=this.scrollers();tops.forEach((top,i)=>{const host=hosts[i];if(host)host.scrollTop=top;});}
      else if(firstLoad)this.timeline.scrollTop=this.timeline.scrollHeight;
      this.settle();if(settled)this.options.settled?.();
    }catch(e){if(!this.disposed && this.generation.current(gen))report(e,this.error);}finally{if(older)this.loadingOlder=false;}
  }
  render():void {
    if(this.disposed || this.suspended){this.renderPending=true;return;}
    this.renderPending=false;this.project();this.armRetries();
  }
  // One pane-owned timer enables whichever Retry becomes due next.
  armRetries():void {
    window.clearTimeout(this.retryTimer);if(this.disposed || this.suspended)return;
    const now=Date.now();let next=Infinity;
    for(const [id,retry] of this.retries){const attempt=this.attempts.get(id);if(!attempt){this.retries.delete(id);continue;}const wait=attempt.retryAt-now;retry.disabled=wait>0;if(wait>0)next=Math.min(next,wait);}
    if(next<Infinity)this.retryTimer=window.setTimeout(()=>this.armRetries(),Math.min(next,0x7fffffff));
  }
  project():void {
    let divided=false,day='';const rows:TimelineRow[]=[];
    for(const row of this.rows){const rowDay=localDayKey(row.ts_ms);if(rowDay && rowDay!==day){day=rowDay;rows.push({dateMs:row.ts_ms,before:messageKey(row)});}if(!divided && (row.ts_ms>this.initialCursor || (row.ts_ms===this.initialCursor && byteCompare(row.ext_msg_id,this.initialCursorID)>0)) && row.delivery_state==='committed'){if(this.initialCursor>0)rows.push({divider:true});divided=true;}rows.push(row);}
    const groups=new Map(this.rows.map((m,i)=>[messageKey(m),groupedMessage(this.rows[i-1],m)]));
    this.list.update(rows,
      timelineKey,
      m=>'divider' in m?el('div','ec-new',tr("js.extchat.new_messages")):'dateMs' in m?el('div','ec-date-sep',dayLabel(m.dateMs)):this.message(m,groups.get(messageKey(m))),
      m=>'divider' in m?'new':'dateMs' in m?dayLabel(m.dateMs):JSON.stringify([m,groups.get(messageKey(m)),userDirectory(this.options.plugin,this.options.workspace).get(m.sender_ext_id)]));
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
        const retry=button(tr("js.extchat.retry"),()=>{void this.sendAttempt(attempt);},'ec-retry');retry.disabled=attempt.retryAt>Date.now();
        this.retries.set(m.client_msg_id,retry);acts.append(retry,holdButton(tr("js.extchat.dismiss"),()=>this.discard(attempt)));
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
    const {api,plugin,workspace,room,ctx}=this.options,parent=this.host.parentElement;if(!parent)return;const panel=detailPanel(parent,tr("js.extchat.members")),body=panel.body,error=el('div','ec-error');let cursor='';
    const more=button(tr("js.extchat.more"),()=>{void load();});
    const load=async():Promise<void>=>{try{const r=await api.call<MembersResult>(api.room(plugin,room.conversation_ext_id)+'/members'+query({workspace_id:workspace,cursor}));const users=userDirectory(plugin,workspace);for(const u of r.users || [])users.set(u.ext_user_id,u);for(const m of r.members || []){const u=users.get(m.ext_user_id),row=el('div','ec-person');row.append(button(u?.display_name || m.ext_user_id,()=>ctx.mention(m.ext_user_id)),el('small','ec-muted',[u?.department,u?.title,m.role].filter(Boolean).join(' / ')));body.append(row);}this.render();cursor=r.next_cursor || '';more.hidden=!cursor;}catch(e){report(e,error);}};
    body.append(error,more);await load();
  }
  openThread(id:string):void {
    const parent=this.host.parentElement;if(!parent)return;
    if(this.threadPane?.options.thread===id && this.threadHost.parentElement===parent){void this.threadPane.load();return;}
    this.closeThread();const retained=this.threads.get(id);this.threads.delete(id);
    const thread=retained || new RoomPane({...this.options,thread:id,settled:()=>{this.pruneThreads();this.options.settled?.();}},false);this.threadPane=thread;
    const panel=detailPanel(parent,tr("js.extchat.thread"),()=>this.closeThread(),this.threadHost);
    panel.body.append(thread.host);if(retained)thread.timeline.scrollTop=thread.timeline.scrollHeight;
    if(!this.suspended)thread.setActive(true);
  }
  // A closed thread kept only for its draft/attempts must not keep its
  // history alive: drop committed rows, keyed DOM (plus signature strings),
  // retry buttons and pagination state, and invalidate in-flight loads.
  // The composer object, outstanding attempt rows and a pendingScroll top
  // survive, so snapshot capture/restore and a later reopen (which lazily
  // refetches) reconcile exactly as for a hand-built minimal pane. Sends
  // still in flight settle against the reduced rows only. Identity is
  // preserved: the same pane stays in `threads`.
  shedHistory():void {
    if(this.disposed)return;
    if(!this.pendingScroll){
      this.pendingScroll=this.scrollers().map(host=>{
        const saved=this.scroll.saved.find(s=>s.host===host)?.top;
        if(saved!==undefined)return saved;
        if(host===this.timeline&&!host.isConnected)return host.scrollTop||this.scrollTopSaved;
        return host.scrollTop;
      });
    }
    this.scroll.saved=[];
    this.generation.next();this.proposalGeneration.next();
    window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
    this.rows=this.rows.filter(m=>!!m.client_msg_id&&this.attempts.has(m.client_msg_id));
    this.list.nodes.clear();this.rowsHost.replaceChildren();this.retries.clear();
    this.hasOlder=false;this.backfillCursor='';this.backfillExhausted=false;this.loadingOlder=false;this.older.hidden=true;
    this.error.textContent='';this.ephemeral.textContent='';
    this.renderPending=true;
  }
  closeThread():void {
    const thread=this.threadPane;if(!thread)return;this.threadPane=null;thread.setActive(false);
    if(thread.hasUnsavedDrafts()){thread.shedHistory();this.threads.set(thread.options.thread!,thread);}else thread.dispose();
  }
  pruneThreads():void { for(const [id,thread] of this.threads)if(!thread.hasUnsavedDrafts()){thread.dispose();this.threads.delete(id);} }
  discard(attempt:Attempt):void {
    const id=attempt.payload.client_msg_id;if(this.attempts.get(id)!==attempt)return;
    this.attempts.delete(id);this.rows=this.rows.filter(m=>m.client_msg_id!==id || m.delivery_state==='committed');this.render();this.options.settled?.();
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
    let delivered:Message|undefined,echoed=false;
    try{const result=await api.send(plugin,p,attempt.files);delivered=result.message;this.rows=mergeMessages(this.rows,[delivered]);this.attempts.delete(p.client_msg_id);}
    catch(e){
      if(e instanceof ApiError){attempt.retryAt=Date.now()+Math.max(0,Number(e.detail.retry_after_ms) || 0);if(typeof e.detail.conversation_ext_id==='string')p.conversation_ext_id=e.detail.conversation_ext_id;}
      echoed=this.attempts.get(p.client_msg_id)!==attempt;
      attempt.error=e instanceof Error?e.message:String(e);pending.conversation_ext_id=p.conversation_ext_id;pending.delivery_state='failed';pending.delivery_error=attempt.error;if(!echoed)this.rows=mergeMessages(this.rows,[pending]);
    }
    this.render();
    // Resolving a folder is separate from delivery: a refresh failure must never
    // turn an authoritative successful send back into a retryable send.
    if(!this.disposed && !echoed)try{await this.options.relocate?.(this,delivered || pending,delivered?undefined:attempt);}catch(e){report(e,this.error);}
    if(delivered)this.options.sent?.(delivered);
    this.settle();this.options.settled?.();
  }
  settle():void{
    window.clearTimeout(this.settleTimer);if(this.disposed || this.suspended)return;this.settleTimer=window.setTimeout(()=>{void this.markVisible();},120);
  }
  detailOccluded():boolean { const drawer=this.host.closest<HTMLElement>('[data-detail-mode]'); return !!drawer && detailOccludes(drawer.dataset.detailMode,coveringDetailOpen(drawer)); }
  readable():boolean { return !this.disposed && !this.suspended && !document.hidden && this.host.isConnected && !this.detailOccluded(); }
  visibleMessage():Message|undefined {
    if(this.options.thread)return;
    const viewport=this.timeline.getBoundingClientRect();let latest:Message|undefined;if(viewport.bottom<=viewport.top || viewport.right<=viewport.left)return;
    for(const m of this.rows){const node=this.list.nodes.get(messageRowKey(m))?.node;if(!node)continue;const box=node.getBoundingClientRect();if(box.bottom>viewport.top && box.bottom<=viewport.bottom+1 && m.delivery_state==='committed')latest=m;}
    return latest;
  }
  async markVisible():Promise<void>{
    if(!this.readable())return;const latest=this.visibleMessage();
    if(!latest)return;const candidate=new ReadCursor(this.cursor.ts,this.cursor.id);if(!candidate.advance(latest))return;
    const {api,plugin,workspace,room}=this.options;
    try{await api.call(api.room(plugin,room.conversation_ext_id)+'/mark-read','POST',{workspace_id:workspace,up_to_ext_msg_id:latest.ext_msg_id,up_to_ts_ms:latest.ts_ms});this.cursor.advance(latest);}catch(e){report(e,this.error);}
  }
  dispose():void{
    if(this.disposed)return;this.disposed=true;this.generation.next();this.proposalGeneration.next();window.clearTimeout(this.settleTimer);window.clearTimeout(this.retryTimer);
    this.threadPane?.dispose();for(const thread of this.threads.values())thread.dispose();this.threads.clear();this.retries.clear();this.threadHost.remove();
  }
}
// Clean panes kept for quick switching. Panes with drafts, undelivered sends or
// pending proposals are protected and do not count against it.
export const cleanPaneCap=8;
export abstract class PaneView<P extends RoomPane> {
  readonly host=el('div','ec-content');abstract readonly sidebar:HTMLElement;
  readonly options:Omit<RoomOptions,'room'>;readonly panes=new Map<string,P>();readonly scroll=new ScrollMemory();
  pane:P|null=null;selected='';rooms:Conversation[]=[];suspended=false;disposed=false;
  // Last server list, and rooms missing from it that stay listed for their drafts.
  source:Conversation[]=[];orphans=new Set<string>();roomsPending=false;synced:P|null=null;
  constructor(options:Omit<RoomOptions,'room'>){this.options=options;}
  get mail():boolean { return false; }
  abstract renderRooms():void;
  paneVisible():boolean { return !this.suspended && !this.disposed; }
  *retainedPanes():Generator<RoomPane> { for(const pane of this.panes.values())yield* pane.retainedPanes(); }
  hasUnsavedDrafts():boolean { for(const pane of this.panes.values())if(pane.hasUnsavedDrafts())return true;return false; }
  // Suspend before detaching the host and resume after attaching it, so the
  // scroll offsets a detached element loses can be carried across.
  setActive(active:boolean):void {
    if(this.disposed || !!this.suspended===!active)return;
    if(!active){this.scroll.capture([this.sidebar]);this.pane?.setActive(false);this.suspended=true;return;}
    this.suspended=false;if(this.roomsPending)this.refreshRooms();this.scroll.restore();this.activate();
  }
  activate():void { if(this.pane && this.paneVisible()){this.pane.setActive(true);this.syncNow(this.pane);} }
  syncNow(pane:P):void {
    if(this.synced===pane)return;this.synced=pane;const {api,plugin,workspace}=this.options;
    void api.call(api.plugin(plugin)+'/sync-now','POST',{workspace_id:workspace,conversation_ext_id:pane.options.room.conversation_ext_id}).catch(e=>report(e,pane.error));
  }
  refreshRooms():void { this.roomsPending=!!this.suspended;if(!this.suspended)this.renderRooms(); }
  update(rooms:Conversation[]):void {
    if(this.disposed)return;
    this.source=rooms;const next=rooms.filter(c=>roomVisible(c,this.options.caps,this.mail)),live=new Map(next.map(c=>[c.conversation_ext_id,c])),orphans=new Set<string>();
    for(const [id,pane] of this.panes){
      const room=live.get(id);
      if(room)pane.updateRoom(room);
      else if(pane.hasUnsavedDrafts()){orphans.add(id);next.push({...pane.options.room,is_archived:true});}
      else{pane.dispose();this.panes.delete(id);if(this.pane===pane)this.pane=null;}
    }
    this.orphans=orphans;this.rooms=next;this.refreshRooms();
  }
  keep(id:string,pane:P):void { this.panes.delete(id);this.panes.set(id,pane);this.trim(); }
  trim():void {
    if(this.panes.size<=cleanPaneCap)return;
    const clean=[...this.panes].filter(([,pane])=>pane!==this.pane && !pane.hasUnsavedDrafts() && !pane.tray.list.nodes.size);
    for(const [id,pane] of clean.slice(0,Math.max(0,clean.length-cleanPaneCap))){pane.dispose();this.panes.delete(id);}
  }
  settled():void {
    if(this.disposed)return;this.trim();
    for(const id of this.orphans)if(!this.panes.get(id)?.hasUnsavedDrafts()){this.update(this.source);return;}
  }
  refresh():void{void this.pane?.load();void this.pane?.proposals();void this.pane?.threadPane?.load();}
  dispose():void{if(this.disposed)return;this.disposed=true;for(const pane of this.panes.values())pane.dispose();this.panes.clear();this.pane=null;}
}
export type ChatPane='rooms'|'timeline';
export class ChatView extends PaneView<RoomPane> {
  readonly sidebar=el('aside','ec-pane ec-sidebar');readonly content=el('div','ec-room-slot');readonly roomRows=el('div','ec-room-rows');readonly list=new KeyedList<Conversation>(this.roomRows);readonly empty=el('p','ec-empty');readonly filters=el('div','ec-room-filters');readonly search=el('input','ec-room-search');filter:RoomFilter='all';searchText='';
  narrow=false;chatPane:ChatPane='rooms';readonly back=button(tr("js.files.back"),()=>this.showPane('rooms'),'ec-button ec-back');
  constructor(options:Omit<RoomOptions,'room'>){
    super(options);
    const localized=(value:string,fallback:string):string=>value.startsWith('js.extchat.')?fallback:value;
    const labels:{id:RoomFilter;label:string}[]=[{id:'all',label:localized(tr("js.extchat.filter_all"),"All")},{id:'unread',label:localized(tr("js.extchat.filter_unread"),"Unread")},{id:'dm',label:localized(tr("js.extchat.filter_dm"),"DM")},{id:'channel',label:localized(tr("js.extchat.filter_channels"),"Channels")}];
    for(const {id,label} of labels){const b=button(label,()=>{this.filter=id;this.renderRooms();},'ec-filter');b.dataset.filter=id;this.filters.append(b);}
    this.search.type='search';this.search.placeholder=tr("js.extchat.search");this.search.setAttribute('aria-label',tr("js.extchat.search"));
    this.search.oninput=()=>{this.searchText=this.search.value;this.renderRooms();};
    this.empty.textContent=tr("js.extchat.no_results");this.empty.hidden=true;this.sidebar.append(this.search,this.filters,this.empty,this.roomRows);this.host.append(this.sidebar,this.content);
  }
  // In one-pane layout the timeline is on screen only after it is opened.
  override paneVisible():boolean { return super.paneVisible() && !(this.narrow && this.chatPane==='rooms'); }
  setNarrow(narrow:boolean):void {
    if(this.disposed || this.narrow===narrow)return;
    const active=document.activeElement;
    // Collapsing must not hide the field in use, nor an unsent draft.
    if(narrow){if(this.sidebar.contains(active))this.chatPane='rooms';else if(this.content.contains(active) || this.pane?.hasUnsavedDrafts())this.chatPane='timeline';}
    this.narrow=narrow;this.layout();
    if(!narrow && active===this.back)this.pane?.timeline.focus({preventScroll:true});
  }
  showPane(next:ChatPane):void {
    if(!this.narrow || this.chatPane===next){this.chatPane=next;return;}
    const active=document.activeElement,hiding=next==='timeline'?this.sidebar:this.content,move=!active || active===document.body || hiding.contains(active);
    this.chatPane=next;this.layout();if(!move || this.suspended)return;
    const target=next==='timeline'?this.pane?.timeline:this.list.nodes.get(this.selected)?.node || this.search;target?.focus({preventScroll:true});
  }
  layout():void {
    if(!this.paneVisible())this.pane?.setActive(false);
    if(this.narrow)this.host.dataset.chatPane=this.chatPane;else delete this.host.dataset.chatPane;
    this.placeBack();this.activate();
  }
  placeBack():void {
    if(!this.narrow || !this.pane)this.back.remove();
    else if(this.back.parentElement!==this.pane.header)this.pane.header.prepend(this.back);
  }
  override renderRooms():void{
    const visible=filterRooms(this.rooms,this.filter || 'all',this.searchText);
    this.empty.hidden=visible.length>0;
    for(const b of this.filters.querySelectorAll('button'))b.setAttribute('aria-pressed',String(b.dataset.filter===this.filter));
    this.list.update(visible,c=>c.conversation_ext_id,c=>{const b=button('',()=>this.pick(c.conversation_ext_id),'ec-room-link'+(this.selected===c.conversation_ext_id?' active':''));
      if(this.selected===c.conversation_ext_id)b.setAttribute('aria-current','true');
      b.append(c.kind==='dm'?avatar(this.options.plugin,c.display_name):icon(c.kind.startsWith('channel_')?'network':'users'));
      const text=el('span','ec-room-text'),top=el('span','ec-room-line'),bottom=el('span','ec-room-line');
      top.append(el('strong','',(c.kind.startsWith('channel_')?'# ':'')+c.display_name));
      if(c.pinned_local || c.is_muted)top.append(el('small','ec-muted',c.pinned_local?'◆':'◇'));
      const ts=c.last_activity_ts_ms || c.last_message_ts_ms;if(ts)top.append(el('time','ec-muted',new Date(ts).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})));
      const preview=c.last_message_preview?(c.kind!=='dm' && c.last_message_sender_name?c.last_message_sender_name+': ':'')+c.last_message_preview:c.topic;
      if(preview)bottom.append(el('small','ec-room-preview',preview));
      if(c.unread_count)bottom.append(el('span','ec-unread'+(c.unread_mention_count?' mention':''),String(c.unread_count)));
      text.append(top);if(bottom.childElementCount)text.append(bottom);b.append(text);return b;},c=>JSON.stringify([c,this.selected===c.conversation_ext_id]));
    if(!this.rooms.length){this.selected='';this.pane=null;this.content.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));this.showPane('rooms');}
    else if(!this.rooms.some(c=>c.conversation_ext_id===this.selected))this.select(filterRooms(this.rooms,'all')[0]!.conversation_ext_id);
  }
  // An explicit pick opens the timeline. Automatic selection leaves the pane alone.
  pick(id:string):void{
    if(id!==this.selected || (!this.pane && id))this.select(id);
    if(this.pane)this.showPane('timeline');
  }
  select(id:string):void{
    this.pane?.setActive(false);this.pane?.threadHost.remove();this.selected=id;this.synced=null;const room=this.rooms.find(c=>c.conversation_ext_id===id);
    if(room){
      const pane=this.panes.get(id) || new RoomPane({...this.options,room,settled:()=>this.settled()},false);this.pane=pane;this.keep(id,pane);
      this.content.replaceChildren(pane.host,...(pane.threadPane?[pane.threadHost]:[]));if(this.narrow)this.placeBack();this.activate();
    }else{this.pane=null;this.content.replaceChildren(el('p','ec-empty',tr("js.extchat.no_rooms")));}
    this.refreshRooms();this.options.selected?.();
  }
}
